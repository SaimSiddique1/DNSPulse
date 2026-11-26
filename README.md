# DNSPulse

DNSPulse demonstrates how a DNS server can keep answering while record publication lags. It is inspired by Doug Aaser’s account of using synthetic DNS propagation checks to inform releases. [Probing DNS at Cloudflare](https://blog.cloudflare.com/probing-dns-at-cloudflare/)

## Run locally

Use Go 1.22 or newer. Run the demo from this directory.

```sh
go run ./cmd/dnspulse demo
```

The demo starts three authoritative DNS simulators on OS-assigned IPv4 loopback UDP ports. It publishes version 1 of `_release.dnspulse.test.`, then pauses delivery of version 2 to `ap-south`. That region keeps returning version 1, so all availability checks continue to pass while freshness moves from `WITHIN GRACE` to `STALE`. The gate blocks the release on the first probe round that observes the non-current version, while it is still within grace. The demo resumes publication, verifies that all regions serve version 2, and closes the sockets and server goroutines before exiting.

## Architecture

```mermaid
flowchart LR
    P[Publisher] -->|Versioned record| R["Authoritative DNS: us-east, eu-west, ap-south"]
    P -->|Expected version| W[Probe workers]
    W <-->|Loopback UDP TXT| R
    W -->|Probe results| G[Release gate]
```

- The in-process publisher distributes immutable versioned records. During the fault, the paused region retains its last record and continues answering wire-format TXT queries.
- Two probe workers query the three regions directly with 250 ms per-request deadlines. The demo polls every 100 ms while waiting for stale classification and recovery.
- A matching, successful authoritative TXT answer passes availability. If the TXT payload has an invalid version or a version newer than expected, availability still passes and freshness is `UNEXPECTED`. A malformed or mismatched reply, or one that fails the probe’s DNS checks, reports `availability=FAIL response=REJECTED` with the reason and measured round-trip time. A timeout or other failure without a received datagram reports `availability=FAIL response=NO_REPLY`.

## Publication grace and DNS TTL

DNSPulse probes the authoritative servers directly. Its publication policy gives the immediately previous version a grace window equal to that version’s configured TTL (one second in the demo). The window starts when the publisher issues the next version and stays fixed even if the lagging authority keeps returning the full TTL. The gate requires the current version in every region from the first probe round onward. Grace affects only the freshness label.

A recursive resolver uses DNS TTL to determine how long it can reuse a cached record after fetching it. Each resolver’s cache timing depends on when it fetched the record. DNSPulse has no recursive resolver or cache in the probe path. [RFC 1035 §4.1.3](https://www.rfc-editor.org/rfc/rfc1035#section-4.1.3)

The prototype uses only the Go standard library. It serves one TXT name over UDP and implements the message forms the demo needs. EDNS, TCP, DNSSEC, and real deployment integration are outside the simulation.

## Verify

```sh
go test ./...
go test -race ./...
go vet ./...
```

The race detector requires a supported target and cgo. On Windows, use a compatible MinGW-w64 compiler. [Go race detector requirements](https://go.dev/doc/articles/race_detector#Requirements)

## Measured results

All three verification commands passed on Windows/amd64 with Go 1.26.11. Ten consecutive runs of `go run ./cmd/dnspulse demo` completed successfully. In every trial, the gate blocked the release while the old version was still within grace and reopened once all regions served version 2.

| Measurement | Min (ms) | Median (ms) | Max (ms) |
| --- | ---: | ---: | ---: |
| Stale classification, from version 2 publication to the first stale observation | 1000.731 | 1001.706 | 1002.171 |
| Recovery, from fault removal to the first current observation in `ap-south` | 99.088 | 99.8005 | 100.205 |

Stale classification includes the one-second publication grace. The gate made its blocking decision in the first probe round, before that measurement ended. Both measurements use timestamps inside the demo and are sensitive to the 100 ms probe interval and local scheduling.

## License

[MIT](LICENSE)
