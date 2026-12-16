# Requirements

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 1a. Requirements: keep it simple, test all code (decided)

These requirements apply to all parts of the design and to all changes.

**Simplicity (KISS)**
- Use the most simple solution that works. First, make each feature in its smallest useful form. Add more only when there is a real need.
- Use the standard library first. A new dependency must have a clear reason, written in the pull request. Do not use frameworks in the Go code.
- Do not add abstractions for possible future needs. Do not add plugin systems or generic "engine" layers. Do not add an interface with only one implementation, unless a test needs it.
- Use one binary, one configuration file and good defaults. The proxy must work with only `otel-swissknife --forward <url>`.
- Make small packages. Each package has one function. Use plain structs and functions, not complex patterns. A person must be able to read the code without the design document.
- If a feature makes the hot path or the code much more complex for a rare case, remove the feature or move it to a later version.

**Speed: the proxy is never the limit (decided)**
- The proxy must not be the bottleneck of an OTLP pipeline. The backends and the network must set the throughput, not the proxy.
- The forward path does only the minimum: read the bytes, decode one time, count, give the request to the other components, and forward the original bytes. The forward path does not share locks with the UI. It does not do work that uses much memory allocation. It does not wait for capture, stats aggregation, the disk or the UI.
- All optional functions (capture, sampling, live tail, persistence, SSE) are not on the hot path. They use channels that have a limit. When they are too busy, they drop data and count it. They do not make forwarding slower.
- When no capture is active, the proxy must add almost no overhead. When captures are active, the forwarding speed must not change. Only the completeness of the capture can decrease.
- The proxy uses all CPU cores. It has goroutines for each connection and each request, a sender for each destination, and sharded counters. There is no global mutex on the hot path.
- Performance is a tested requirement. Benchmarks and a load test in CI (section 9) stop the build when performance becomes worse than a threshold.

**Tests**
- Each package has unit tests. Use table-driven tests when possible. Logic without a test is not complete.
- Each bug fix has a test that fails before the fix.
- Each feature updates its documents, examples and Grafana dashboards (`dashboards/`) in the same pull request. A metric of the proxy that is added, changed or removed must also change in the dashboards. Tests examine the format of the dashboards.
- End-to-end tests run in one process. A fake exporter sends OTLP (gRPC and HTTP, protobuf and JSON, gzip) through the proxy to fake backends. The fake backends can answer with success, partial success, errors and delays, and they can disconnect. The tests examine forwarding, answers to the client, retries, stats, capture, sampling, resend and the Composer.
- Use fuzz tests for all code that parses input: OTLP HTTP and JSON decoding, the filter rule parser and the placeholder expansion of the Composer.
- Concurrency: All tests run with `-race`. Tests change receivers and destinations at runtime while there is load.
- Benchmarks measure the hot path (receive and forward, filter matching). CI keeps the results, thus a decrease in performance is visible.
- UI: Component tests use Vitest and Preact Testing Library. A small Playwright smoke test runs against the real binary. It examines these functions: the overview opens, a capture fills, a resend shows the answer of the backend, and the theme changes.
- Dashboards: A change that adds, removes or renames a self-metric also updates the Grafana dashboards in `dashboards/`, in the same pull request. This is the same rule as for the documents and the examples. A test fails when a metric is not in a dashboard (see [Grafana dashboards](dashboards.md)).
- CI runs lint (`golangci-lint`), unit tests, race tests, end-to-end tests and UI tests for each push. Do not merge when CI fails. CI shows the test coverage. The target is 80% for Go packages **[guess]**. Tests that examine real behavior are more important than this number.

## 9. Performance targets **[guess]**

The proxy is for tests and troubleshooting, with one instance. Usual rates are from hundreds to tens of thousands of items per second, for a limited time. The targets below make sure that the proxy does not slow the flow while you troubleshoot it. They are not a statement that the proxy is a production gateway.

Requirement (1a): The proxy is never the limit. These targets make this requirement measurable **[guess, adjust them after the first benchmarks]**:

- Latency that the proxy adds on the forward path (the time of the backend is not included): p99 less than 1 ms for usual requests (≤ 1 MiB), at 100k items/s.
- Throughput: a minimum of 200k spans/s (or the same number of data points or log records) on 4 cores, with forwarding to one destination. The forwarding rate must be the same with one active capture. Capture can drop data, but forwarding must not become slower.
- With load balancing by `traceID` across 3 endpoints: a minimum of 100k spans/s on 4 cores.
- CPU: less than 0.1 core for each 10k items/s. The configuration sets the memory limit. No queue is without a limit.
- Procedure to examine the targets:
  - Go benchmarks for decode, count, filter match and split.
  - A load test in one process (generator, proxy, null backend) in CI, with thresholds.
  - A comparison of "exporter to backend" and "exporter to proxy to backend". The throughput must be the same.
