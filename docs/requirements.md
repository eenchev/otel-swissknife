# Requirements

These requirements apply to all parts of the tool and to all changes. The lint, complexity and coverage rules are in [code quality](CODE-QUALITY.md).

## Simplicity (KISS)

- Use the most simple solution that works. First, make each feature in its smallest useful form. Add more only when there is a real need.
- Use the standard library first. A new dependency must have a clear reason, written in the pull request. See [dependencies](DEPENDENCIES.md). Do not use frameworks in the Go code.
- Do not add abstractions for possible future needs. Do not add plugin systems or generic "engine" layers. Do not add an interface with only one implementation, unless a test needs it.
- Use one binary, one configuration file and good defaults. The proxy must work with only `otel-swissknife --forward <url>`.
- Make small packages. Each package has one function. Use plain structs and functions, not complex patterns.
- If a feature makes the hot path or the code much more complex for a rare case, do not add the feature.

## Speed: the proxy is never the limit

- The proxy must not be the bottleneck of an OTLP pipeline. The backends and the network must set the throughput, not the proxy.
- The forward path does only the minimum: read the bytes, decode one time, run the opt-in transforms and sampling, and give the request to the destination queues. It does not share locks with the UI, and it does not wait for captures, stats, checks, the disk or the UI.
- All inspection (stats, checks, detectors, captures, the live tail, persistence) is not on the forward path. It uses queues that have a limit. When it is too busy, it drops work and counts it. It does not make forwarding slower.
- The proxy uses all CPU cores: a goroutine for each connection and each request, and workers for each destination. There is no global mutex on the forward path.
- `BenchmarkHandle` in `internal/e2e` measures the forward path for a request with 100 spans: `go test ./internal/e2e -bench . -benchmem`. Run it before and after a change to the forward path.

The proxy is for tests and troubleshooting, with one instance. Usual rates are from hundreds to tens of thousands of items per second, for a limited time. The [load generator](load-generator.md) can send up to 10000 requests per second to examine a backend or the proxy.

## Tests

- Each package with logic has unit tests. Use table-driven tests when possible. Logic without a test is not complete.
- Each bug fix has a test that fails before the fix.
- Each feature updates its documents, examples and Grafana dashboards (`dashboards/`) in the same pull request. A self-metric that is added, changed or removed must also change in the dashboards. A test fails when a metric is not in a dashboard (see [Grafana dashboards](dashboards.md)).
- The configuration examples in `examples/` and in the documents must load. Tests in `internal/config` load each of them with the real configuration loader.
- End-to-end tests in `internal/e2e` run a proxy in one process, in front of a fake backend or a second proxy. They examine forwarding, answers to the client, retries, stats, captures, sampling, resend, replay, the load generator, the MCP server and the health endpoints.
- Concurrency: All Go tests run with `-race`.
- UI: Component tests use Vitest and Preact Testing Library.
- CI runs lint, unit tests, race tests, end-to-end tests and UI tests for each push. Do not merge when CI fails. CI fails when the total coverage of the Go code is less than 65%. Each new feature must have a minimum of 80% coverage of its own code (end-to-end tests count).
