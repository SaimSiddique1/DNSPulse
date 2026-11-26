package pulse

import (
	"context"
	"fmt"
	"io"
	"time"
)

const (
	demoTTL       = 1
	probeInterval = 100 * time.Millisecond
	probeTimeout  = 250 * time.Millisecond
	probeWorkers  = 2
)

// Demo runs the publication, fault, and recovery scenario on local UDP sockets.
func Demo(ctx context.Context, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	p := publisher{ttl: demoTTL}
	defer func() {
		for _, r := range p.regions {
			r.close()
		}
		fmt.Fprintf(out, "\nStopped %d local DNS servers.\n", len(p.regions))
	}()

	fmt.Fprintln(out, "DNSPulse probing TXT _release.dnspulse.test.")
	for _, name := range []string{"us-east", "eu-west", "ap-south"} {
		r, err := startRegion(name)
		if err != nil {
			return fmt.Errorf("start %s: %w", name, err)
		}
		p.regions = append(p.regions, r)
		fmt.Fprintf(out, "  %-8s listening on %s/udp\n", r.name, r.conn.LocalAddr())
	}

	want := p.publish()
	runProbe := func() []probeResult {
		return probeAll(ctx, p.regions, want, probeWorkers, probeTimeout)
	}
	results := runProbe()
	report(out, "Healthy publication", p.regions, want, results)
	if !releaseAllowed(results) {
		return fmt.Errorf("initial publication failed")
	}

	faultIndex := len(p.regions) - 1
	p.paused = p.regions[faultIndex]
	want = p.publish()
	fmt.Fprintf(out, "\nPaused publication in %s. Publication grace is %d s (previous record TTL).\n", p.paused.name, want.previous.ttl)
	results = runProbe()
	report(out, "First probe after fault injection", p.regions, want, results)
	if !availableEverywhere(results) || results[faultIndex].version != want.previous.version {
		return fmt.Errorf("fault did not preserve availability and the previous TXT version")
	}

	ticker := time.NewTicker(probeInterval)
	defer ticker.Stop()
	for results[faultIndex].state != stale {
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for stale answer: %w", ctx.Err())
		case <-ticker.C:
			results = runProbe()
		}
	}
	report(out, "Stale publication detected", p.regions, want, results)
	if !availableEverywhere(results) || releaseAllowed(results) {
		return fmt.Errorf("expected all availability checks to pass with the release blocked")
	}
	fmt.Fprintf(out, "Stale classification latency (publication to stale observation) = %s\n",
		results[faultIndex].observed.Sub(want.started).Round(time.Microsecond))

	released := time.Now()
	p.resume()
	fmt.Fprintf(out, "\nResumed publication in %s.\n", p.regions[faultIndex].name)
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for recovery: %w", ctx.Err())
		case <-ticker.C:
			results = runProbe()
		}
		if releaseAllowed(results) {
			break
		}
	}
	report(out, "Publication recovered", p.regions, want, results)
	fmt.Fprintf(out, "Recovery latency (fault removal to current observation in %s) = %s\n",
		p.regions[faultIndex].name, results[faultIndex].observed.Sub(released).Round(time.Microsecond))
	return nil
}

func availableEverywhere(results []probeResult) bool {
	for _, result := range results {
		if result.state == unavailable {
			return false
		}
	}
	return true
}

func report(out io.Writer, phase string, regions []*region, want publication, results []probeResult) {
	fmt.Fprintf(out, "\n%s (expected version %d)\n", phase, want.current.version)
	for i, result := range results {
		latency := result.rtt.String()
		if result.rtt == 0 {
			latency = "below timer resolution"
		}
		if result.state == unavailable {
			response := "REJECTED"
			if result.observed.IsZero() {
				response, latency = "NO_REPLY", "-"
			}
			fmt.Fprintf(out, "  %-8s availability=FAIL response=%s latency=%s freshness=%s (%v)\n",
				regions[i].name, response, latency, result.state, result.err)
			continue
		}
		version := fmt.Sprint(result.version)
		if result.err != nil {
			version = "-"
		}
		fmt.Fprintf(out, "  %-8s availability=PASS latency=%s freshness=%s version=%s ttl=%ds",
			regions[i].name, latency, result.state, version, result.ttl)
		if result.err != nil {
			fmt.Fprintf(out, " (%v)", result.err)
		}
		fmt.Fprintln(out)
	}
	if releaseAllowed(results) {
		fmt.Fprintln(out, "  Simulated deployment: ALLOWED")
	} else {
		fmt.Fprintln(out, "  Simulated deployment: BLOCKED")
	}
}
