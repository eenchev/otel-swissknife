# OTEL swissknife design

Status: v1.0 draft, 2026-12-16. The mark **[guess]** shows an assumption that is not yet confirmed.

**Scope:** OTEL swissknife is a tool for tests and troubleshooting only. It is not a distributed tool, and it is not for permanent production pipelines. It runs as one instance (one replica). Its captures, stats and UI are in the memory of that instance. Do not run more than one replica. Use the tool for a limited time to examine or test a flow, then remove it.

All documents use ASD-STE100 Simplified Technical English. When you add or change a feature, update these items in the same change:

- the related document;
- the examples;
- the Grafana dashboards in `dashboards/`, if the feature adds, changes or removes a metric of the proxy.

| Document | Contents (sections) |
|---|---|
| [Architecture](architecture.md) | the purpose of the tool (1), components (2), receivers (2.1), pipeline (2.2), request lifecycle and bulk exports (2.5), stats (2.4) |
| [Requirements](requirements.md) | simplicity (KISS), tests, speed (1a), performance targets (9) |
| [Forwarding](forwarding.md) | fan-out, primary passthrough, retries, load balancing (2.3) |
| [Capture](capture.md) | filter model (3), sampling (3a), buffers, retention, persistence (4) |
| [Checks](checks.md) | schema and semantic-convention checks on the live data |
| [Sampling](sampling.md) | opt-in head and tail sampling of the forwarded traces |
| [Tail-sampling simulator](tail-sampling.md) | Collector tail_sampling policies run on captured traces |
| [Clock-skew detector](clock-skew.md) | services whose clocks do not agree with the proxy |
| [Pipeline map](pipeline-map.md) | live map of services, senders, receivers and destinations |
| [Duplicate detector](duplicates.md) | items that the proxy receives more than one time |
| [PII scanner](pii.md) | personal data and secrets in the data, and the redact steps |
| [Backend limits](limits.md) | data over the limits of a backend: request size, attribute length, label count |
| [Cardinality explorer](cardinality.md) | series for each metric and the attributes that cause them |
| [Trace view](trace-view.md) | waterfall, log and trace correlation, exemplars |
| [Protocol bridges](protocol-bridges.md) | Zipkin, Jaeger and Prometheus remote write changed to OTLP |
| [Transforms and filters](transforms-and-filters.md) | OTTL steps that change and filter the forwarded data, with a test on captured items |
| [MCP server](mcp.md) | `otel-swissknife-mcp`: read and write tools for AI agents, tokens, mTLS to the proxy, metrics |
| [Credentials](credentials.md) | `${env:VAR}` and `${file:/path}` references for secrets |
| [Collector config lint](collector-lint.md) | Collector config and OTTL checks with underlines in the editor |
| [Load generator](load-generator.md) | send a composed request at a set rate, with workers, to a destination or the pipeline |
| [Record and replay](replay.md) | replay captures with speed, rate, time shift and loops |
| [Config reload and endpoint lock](config-reload.md) | identity from the file only, reload by SIGHUP or HTTP |
| [Capture storage](storage.md) | file, SQLite and S3-compatible stores for persisted captures |
| [Storage retention](retention.md) | age and size caps for the stored captures |
| [Connection test](connection-test.md) | step-by-step check of DNS, TCP, TLS, mTLS and credentials for a destination |
| [Kafka](kafka.md) | Kafka receiver and Kafka destination for OTLP messages |
| [UI sign-in](ui-auth.md) | optional basic auth and OpenID Connect sign-in for the UI and the API |
| [Destination stats](destination-stats.md) | optional latency, payload and batch-size histograms for each destination |
| [Fault injection](fault-injection.md) | latency, errors, timeouts and partial success for each destination |
| [Edit, resend and compose](resend-and-composer.md) | edit and resend captured data (3b), the Composer for custom OTLP requests (3c) |
| [Web UI and API](ui-and-api.md) | screens, Preact, theme (6), REST and SSE API (5) |
| [Configuration](configuration.md) | configuration file and flags (7), runtime control of receivers and destinations (6a) |
| [Operations](operations.md) | installation on a laptop, Docker and Kubernetes (7a), logs and metrics of the proxy (7b) |
| [Grafana dashboards](dashboards.md) | dashboards for the self-metrics, one row for each feature area, and their tests |
| [Decisions](decisions.md) | libraries (8), milestones (10), decision log (11) |
| [Code quality](CODE-QUALITY.md), [Dependencies](DEPENDENCIES.md), [Releasing](RELEASING.md) | rules for code, dependency updates and releases |
