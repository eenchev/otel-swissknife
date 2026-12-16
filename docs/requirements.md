# Requirements

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 1a. Requirements: keep it simple, test everything (decided)

These apply to every part of the design and every change.

**KISS**
- Choose the simplest thing that works. A feature in this doc is built first in its smallest useful form; extras come only when a real need shows up.
- Standard library first. A new dependency needs a clear reason (written in the PR); no frameworks on the Go side.
- No speculative abstraction: no plugin systems, no generic "engine" layers, no interfaces with a single implementation unless a test needs the seam.
- One binary, one config file, sensible defaults: it must work with `otel-swissknife --forward <url>` and nothing else.
- Small packages with one job each; plain structs and functions over clever patterns. Code should be readable without the design doc.
- If a feature makes the hot path or the code noticeably more complex for a rare case, cut or defer it.

**Fast: never the limiter (decided)**
- The proxy must not be the bottleneck of any OTLP pipeline it sits in. Throughput through it should be bounded by the backends and the network, not by the proxy.
- The forward path does the minimum: read bytes, decode once, count, hand off, forward the original bytes. No locks shared with the UI, no allocation-heavy work, no waiting on capture, stats aggregation, disk or UI.
- Everything optional (capture, sampling, live tail, persistence, SSE) runs off the hot path behind bounded channels and drops-and-counts under pressure instead of slowing forwarding.
- With nothing captured, the proxy must add negligible overhead; with captures active, forwarding speed must stay the same and only capture completeness may drop.
- Scales with cores: per-connection/per-request goroutines, per-destination senders, sharded counters (no global mutex on the hot path).
- Performance is a tested requirement: benchmarks and a load test in CI (section 9) fail the build on regressions beyond a threshold.

**Testing**
- Every package has unit tests; table-driven where it fits. Logic without a test is not done.
- Every bug fix comes with a test that fails before the fix.
- End-to-end tests run in-process: a fake exporter sends OTLP (gRPC and HTTP, protobuf and JSON, gzip) through the proxy to fake backends that can answer success, partial success, errors, delays and disconnects. They check forwarding, client-visible responses, retries, stats, capture, sampling, resend and composer.
- Fuzz tests for everything that parses input: OTLP HTTP/JSON decoding, the filter rule parser, the composer's placeholder expansion.
- Concurrency: all tests run with `-race`. Runtime switching of receivers and destinations is tested under load.
- Benchmarks for the hot path (receive → forward, filter matching), tracked so regressions are visible.
- UI: component tests with Vitest + Preact Testing Library, and a small Playwright smoke suite against the real binary (overview loads, a capture fills, a resend shows the backend answer, theme switch).
- CI runs lint (`golangci-lint`), unit, race, e2e and UI tests on every push; nothing merges red. Coverage is reported; target 80% for Go packages **[guess]**, but meaningful tests matter more than the number.

## 9. Performance targets **[guess]**

Sidecar: modest rates (hundreds to a few thousand items/s), tight memory. Gateway: tens of thousands of items/s.

Requirement (1a): the proxy is never the limiter. Targets to make that measurable **[guess, to calibrate with the first benchmarks]**:

- Added latency on the forward path (excluding the backend's own time): p99 under 1 ms for typical requests (≤ 1 MiB), at 100k items/s.
- Throughput: at least 200k spans/s (or equivalent data points / log records) on 4 cores with forwarding to one destination, and the same forwarding rate with one active capture (capture may drop, forwarding may not slow).
- With load balancing by `traceID` across 3 endpoints: at least 100k spans/s on 4 cores.
- CPU per 10k items/s under 0.1 core; memory bounded by config, no unbounded queues.
- How it is checked: Go benchmarks for decode, count, filter match, split; an in-process load test (generator → proxy → null backend) run in CI with thresholds; a comparison run "exporter → backend" vs "exporter → proxy → backend" showing the same throughput.
