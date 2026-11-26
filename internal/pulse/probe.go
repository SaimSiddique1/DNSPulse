package pulse

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

type freshness string

const (
	unavailable freshness = "UNAVAILABLE"
	current     freshness = "CURRENT"
	pending     freshness = "WITHIN TTL"
	stale       freshness = "STALE"
	unexpected  freshness = "UNEXPECTED"
)

func (p publication) assess(version uint64, observed time.Time) freshness {
	switch {
	case version == 0 || version > p.current.version:
		return unexpected
	case version == p.current.version:
		return current
	case version == p.previous.version &&
		observed.Before(p.started.Add(time.Duration(p.previous.ttl)*time.Second)):
		return pending
	default:
		return stale
	}
}

type probeResult struct {
	state    freshness
	version  uint64
	ttl      uint32
	rtt      time.Duration
	observed time.Time
	err      error
}

func probe(ctx context.Context, timeout time.Duration, addr string, want publication) (result probeResult) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result.state = unavailable

	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", addr)
	if err != nil {
		result.err = err
		return
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		result.err = err
		return
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	var idBytes [2]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		result.err = err
		return
	}
	id := binary.BigEndian.Uint16(idBytes[:])
	query := txtQuery(id)
	start := time.Now()
	if _, err := conn.Write(query); err != nil {
		result.err = err
		return
	}
	var packet [maxPacket + 1]byte
	n, err := conn.Read(packet[:])
	result.observed = time.Now()
	result.rtt = result.observed.Sub(start)
	if err != nil {
		result.err = err
		return
	}
	value, ttl, err := readTXT(packet[:n], id)
	if err != nil {
		result.err = err
		return
	}
	result.ttl = ttl
	number, ok := strings.CutPrefix(value, "version=")
	version, err := strconv.ParseUint(number, 10, 64)
	if !ok || err != nil || version == 0 {
		result.state = unexpected
		result.err = fmt.Errorf("invalid TXT version %q", value)
		return
	}
	result.version = version
	result.state = want.assess(version, result.observed)
	return
}

func probeAll(ctx context.Context, regions []*region, want publication, concurrency int, timeout time.Duration) []probeResult {
	results := make([]probeResult, len(regions))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(max(1, concurrency), len(regions)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				results[i] = probe(ctx, timeout, regions[i].conn.LocalAddr().String(), want)
			}
		}()
	}
	for i := range regions {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	return results
}

func releaseAllowed(results []probeResult) bool {
	if len(results) == 0 {
		return false
	}
	for _, result := range results {
		if result.state != current {
			return false
		}
	}
	return true
}
