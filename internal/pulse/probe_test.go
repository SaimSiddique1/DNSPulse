package pulse

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestFreshnessUsesPreviousPublicationTTL(t *testing.T) {
	start := time.Unix(100, 0)
	want := publication{
		current:  record{version: 4, ttl: 60},
		previous: record{version: 3, ttl: 2},
		started:  start,
	}
	for _, tc := range []struct {
		name    string
		version uint64
		elapsed time.Duration
		state   freshness
	}{
		{"current even long after publication", 4, time.Hour, current},
		{"previous just before expiry", 3, 2*time.Second - time.Nanosecond, pending},
		{"previous at expiry", 3, 2 * time.Second, stale},
		{"older than previous", 2, 0, stale},
		{"unexpected future version", 5, 0, unexpected},
		{"missing version", 0, 0, unexpected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := want.assess(tc.version, start.Add(tc.elapsed))
			if got != tc.state {
				t.Fatalf("freshness = %s, want %s", got, tc.state)
			}
			if allowed := releaseAllowed([]probeResult{{state: current}, {state: got}}); allowed != (got == current) {
				t.Fatalf("release allowed = %t for state %s", allowed, got)
			}
		})
	}
	if releaseAllowed(nil) || releaseAllowed([]probeResult{{state: unavailable}}) {
		t.Fatal("gate allowed a release without a current result")
	}
}

func TestPublicationFaultAndRecoveryOverUDP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := publisher{ttl: 3}
	for _, name := range []string{"us-east", "eu-west", "ap-south"} {
		r, err := startRegion(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.close)
		p.regions = append(p.regions, r)
	}
	probeRegions := func(want publication) []probeResult {
		return probeAll(ctx, p.regions, want, 2, time.Second)
	}

	first := p.publish()
	if results := probeRegions(first); !releaseAllowed(results) {
		t.Fatalf("baseline release blocked: %+v", results)
	}
	p.paused = p.regions[1]
	next := p.publish()
	// Make the deadline unambiguously past without sleeping.
	next.started = time.Time{}
	results := probeRegions(next)
	if !availableEverywhere(results) || releaseAllowed(results) ||
		results[0].state != current || results[2].state != current ||
		results[1].state != stale || results[1].version != first.current.version ||
		results[1].ttl != first.current.ttl {
		t.Fatalf("expected only eu-west to be stale and all regions available: %+v", results)
	}

	p.resume()
	if results := probeRegions(next); !releaseAllowed(results) {
		t.Fatalf("release blocked after recovery: %+v", results)
	}
}

func TestProbeTimesOutOnSilentSocket(t *testing.T) {
	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	result := probe(context.Background(), 50*time.Millisecond, listener.LocalAddr().String(), publication{})
	var networkError net.Error
	if result.state != unavailable || !errors.As(result.err, &networkError) || !networkError.Timeout() {
		t.Fatalf("expected unavailable on timeout, got %+v", result)
	}
	if got := reportSingleProbe(result); !strings.Contains(got, "availability=FAIL response=NO_REPLY") {
		t.Fatalf("unexpected timeout report: %s", got)
	}
}

func TestProbeResponseReporting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   func([]byte) []byte
		state    freshness
		reported string
	}{
		{"malformed", func(packet []byte) []byte { return packet[:1] }, unavailable, "availability=FAIL response=REJECTED"},
		{"mismatched ID", func(packet []byte) []byte {
			packet[0] ^= 1
			return packet
		}, unavailable, "availability=FAIL response=REJECTED"},
		{"invalid version", func(packet []byte) []byte {
			copy(packet[len(packet)-len("version=1"):], "unversion")
			return packet
		}, unexpected, "freshness=UNEXPECTED version=-"},
		{"future version", func(packet []byte) []byte {
			packet[len(packet)-1] = '2'
			return packet
		}, unexpected, "freshness=UNEXPECTED version=2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			if err := listener.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			want := publication{current: record{version: 1, ttl: 1}}
			addr := listener.LocalAddr().String()
			done := make(chan probeResult, 1)
			go func() { done <- probe(context.Background(), 2*time.Second, addr, want) }()
			var packet [maxPacket]byte
			n, peer, err := listener.ReadFromUDP(packet[:])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := listener.WriteToUDP(tc.change(txtResponse(packet[:n], want.current)), peer); err != nil {
				t.Fatal(err)
			}
			result := <-done
			if result.state != tc.state || result.observed.IsZero() || releaseAllowed([]probeResult{result}) {
				t.Fatalf("unexpected probe result: %+v", result)
			}
			got := reportSingleProbe(result)
			if !strings.Contains(got, tc.reported) || (tc.state == unexpected && !strings.Contains(got, "availability=PASS")) {
				t.Fatalf("unexpected report: %s", got)
			}
		})
	}
}

func reportSingleProbe(result probeResult) string {
	var out bytes.Buffer
	report(&out, "Probe", []*region{{name: "test"}}, publication{}, []probeResult{result})
	return out.String()
}
