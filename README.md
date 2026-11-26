# DNSPulse

DNSPulse demonstrates how a DNS server can keep answering while record publication lags. It is inspired by Doug Aaser’s account of using synthetic DNS propagation checks to inform releases. [Probing DNS at Cloudflare](https://blog.cloudflare.com/probing-dns-at-cloudflare/)

## Run locally

Use Go 1.22 or newer. Run the demo from this directory.

```sh
go run ./cmd/dnspulse demo
```

The demo starts three authoritative DNS simulators on OS-assigned IPv4 loopback UDP ports. It publishes version 1 of `_release.dnspulse.test.`, then pauses delivery of version 2 to `ap-south`. That region keeps returning version 1, so all availability checks continue to pass while freshness moves from `WITHIN TTL` to `STALE`. The gate blocks the release. The demo resumes publication, verifies that all regions serve version 2, and closes the sockets and server goroutines before exiting.

## How it works

- The in-process publisher distributes immutable versioned records. During the fault, the paused region retains its last record and continues answering wire-format TXT queries.
- Two probe workers query the three regions directly with 250 ms per-request deadlines. Each valid authoritative TXT answer passes availability and reports its round-trip time, version, and DNS TTL. The demo polls every 100 ms while waiting for detection and recovery.
- The immediately previous version gets a one-second grace window measured from the new publication, using the previous record’s configured TTL. The grace window expires even if each stale answer advertises a full TTL. The gate requires the current version everywhere, including during the grace window.

The prototype uses only the Go standard library. It serves one TXT name over UDP and implements the DNS message forms the demo needs. It models TTL as a publication grace period and queries authorities directly. Recursive caching, EDNS, TCP, DNSSEC, and real deployment integration are outside the simulation.

## Verify

```sh
go test ./...
go test -race ./...
go vet ./...
```

The race detector requires a supported target and cgo. On Windows, use a compatible MinGW-w64 compiler. [Go race detector requirements](https://go.dev/doc/articles/race_detector#Requirements)

## Measured results

All three verification commands passed on Windows/amd64 with Go 1.26.11, and the demo exited successfully. In the recorded run, all three regions passed availability throughout the fault. The release stayed blocked until every region served version 2.

| Measurement | Observed |
| --- | ---: |
| Version 2 publication to first stale observation, including the 1 s TTL grace | 1.001557 s |
| Fault removal to first current observation in `ap-south` | 99.288 ms |

These are loopback measurements from one run. The probe interval and local scheduler affect the timings.
