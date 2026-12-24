# OTEL SwissKnife documentation

These documents tell how OTEL SwissKnife operates. They agree with the code. Tests load the configuration examples in the documents and in `examples/`.

**Scope:** OTEL SwissKnife is a tool for tests and troubleshooting only. It is not for permanent production pipelines. By default it runs as one instance (one replica). Its captures, stats and UI are in the memory of that instance. The only exception is the opt-in distributed [roles](roles.md): main, ingestor and analyzer processes that share only the shared storage. Do not run more than one replica of a standalone proxy. Use the tool for a limited time to examine or test a flow, then remove it.

All documents use ASD-STE100 Simplified Technical English. When you add or change a feature, update these items in the same change:

- the related document;
- the examples;
- the Grafana dashboards in `dashboards/`, if the feature adds, changes or removes a metric of the proxy.

| Document | Contents |
|---|---|
| [Architecture](architecture.md) | the purpose of the tool, packages, receivers, pipeline, request records, stats |
| [Requirements](requirements.md) | simplicity (KISS), speed, tests |
| [Forwarding](forwarding.md) | fan-out, the answer to the client, retries, black hole, load balancing |
| [Capture](capture.md) | filters, the live tail, capture sampling, buffers, definitions and sessions |
| [Distributed capture](distributed-capture.md) | design note: capture split, partitions and common ingestion for more than one ingestor |
| [Shared storage contracts](shared-storage.md) | raw ingress archive (segments, manifests, leases, checkpoints, compaction, retention) and instance-status registry on a folder or S3 |
| [Runtime roles](roles.md) | standalone, main, ingestor and analyzer: what each role runs, the settings it accepts, the metrics listener of the headless roles |
| [High availability of Main](high-availability.md) | more than one Main: the leader election, the standby page, the load balancer, Kubernetes |
| [Kafka log](kafka-log.md) | Kafka as the durable log between the ingestors and the analyzers (optional): topic, positions, archive, failures, replay |
| [Distributed ingestion](ingest.md) | the ingestor boundary: one versioned ingress event for all receivers, durable commit to the ingress archive, provenance |
| [Capture diff](capture-diff.md) | compare two captures or time windows: missing attributes, changed cardinality |
| [Capture bundles](bundles.md) | one redacted file with the items and stats of a capture, export and import |
| [Profiles](profiles.md) | the development OTLP profiles signal: receive, forward, filter by function, the function table |
| [Checks](checks.md) | schema and semantic-convention checks on the live data |
| [Telemetry contracts](contracts.md) | user-written rules for telemetry, checked in CI or on a capture |
| [Contracts in CI](contracts-ci.md) | `contract run` and `contract check`, output formats, baseline, GitHub Action |
| [Compare destinations](compare-destinations.md) | the same items sent to several backends, with their answers compared |
| [Sampling](sampling.md) | opt-in head and tail sampling of the forwarded traces |
| [Tail-sampling policies](tail-sampling.md) | Collector tail_sampling policies run on captured traces |
| [Span-metrics preview](span-metrics.md) | the RED metrics of the Collector spanmetrics connector from captured spans |
| [Clock-skew detector](clock-skew.md) | services whose clocks do not agree with the proxy |
| [Pipeline map](pipeline-map.md) | live map of services, senders, receivers and destinations |
| [Duplicate detector](duplicates.md) | items that the proxy receives more than one time |
| [PII scanner](pii.md) | personal data and secrets in the data, and the redact steps |
| [Backend limits](limits.md) | data over the limits of a backend: request size, attribute length, label count |
| [Cardinality explorer](cardinality.md) | series for each metric and the attributes that cause them |
| [Trace view](trace-view.md) | waterfall, service map of a trace, log and trace correlation, exemplars |
| [Rate chart](rate-chart.md) | the chart of each signal view: items, requests, bytes, span duration or samples per second, event marks and key numbers |
| [Protocol bridges](protocol-bridges.md) | Zipkin, Jaeger and Prometheus remote write changed to OTLP |
| [Transforms and filters](transforms-and-filters.md) | OTTL steps that change and filter the forwarded data, with a test on captured items |
| [MCP server](mcp.md) | `otel-swissknife-mcp`: read and write tools for AI agents, tokens, mTLS to the proxy, metrics |
| [Credentials](credentials.md) | `${env:VAR}` and `${file:/path}` references for secrets |
| [Accessibility and keyboard](accessibility.md) | keys, focus, labels and contrast of the web UI |
| [Code editors](code-editors.md) | syntax colors and the Format button of the JSON, YAML and OTTL editors |
| [Collector config generator](collector-config-generator.md) | a Collector config made from the live settings, with notes and lint findings |
| [Collector config lint](collector-lint.md) | Collector config and OTTL checks with underlines in the editor |
| [Collector compatibility](collector-compatibility.md) | Check a Collector config for one distribution and release |
| [Load generator](load-generator.md) | send a composed request at a set rate, with workers, to a destination or the pipeline |
| [Record and replay](replay.md) | replay captures with speed, rate, time shift and loops |
| [Config reload and endpoint lock](config-reload.md) | identity from the file only, reload by SIGHUP or HTTP |
| [Capture storage](storage.md) | file, SQLite and S3-compatible stores for persisted captures: instance identity, partitions, segments, migration, encryption |
| [Raw retention](retention.md) | age and size caps for the raw items, in memory and in the store |
| [Stats history](stats-history.md) | statistics in 1m and 1h steps, kept for weeks after the raw items expire |
| [Connection test](connection-test.md) | step-by-step check of DNS, TCP, TLS, mTLS and credentials for a destination |
| [Kafka](kafka.md) | Kafka receiver and Kafka destination for OTLP messages |
| [OpAMP agents](opamp.md) | optional OpAMP server: the agent list, health, effective config, remote config and restart |
| [OTel Arrow](arrow.md) | optional OTel Arrow receiver and Arrow destination, Arrow and OTLP sizes side by side |
| [Public demo](demo.md) | the recorded demo on Cloudflare: how it is recorded, served and deployed |
| [Pipeline simulation](pipeline-simulation.md) | a draft pipeline run on captured data in memory: counts and reasons for each stage and destination, no data sent |
| [OTLP conformance tests](conformance.md) | the support matrix of transports, payloads, compression and signals, tested in CI, also against several Collector versions |
| [Performance](performance.md) | big item lists, pages that load on first open, benchmarks in CI |
| [Receiver authentication](receiver-auth.md) | bearer tokens, TLS and mTLS on the receivers, CORS on OTLP/HTTP |
| [UI sign-in](ui-auth.md) | optional basic auth and OpenID Connect sign-in for the UI and the API |
| [Security](security.md) | localhost default, browser guards (DNS rebinding, CSRF, security headers), sign-in, endpoint lock, secrets, input limits, MCP server |
| [Destination stats](destination-stats.md) | optional latency, payload and batch-size histograms for each destination |
| [Compression and batching](batching.md) | optional gzip, zstd and snappy compression, and optional batching, for each destination, with the answer of each backend for each batch |
| [Fault injection](fault-injection.md) | latency, errors, timeouts and partial success for each destination |
| [Edit, resend and compose](resend-and-composer.md) | edit and resend captured data, the Composer for custom OTLP requests |
| [Health](health.md) | the page about SwissKnife itself, the red dot, `GET /health` |
| [Web UI and API](ui-and-api.md) | top tabs, sidebar, ⚙ menu, dialogs, item lists with time filters, Preact, theme, REST API |
| [Item feed](item-feed.md) | how the item list gets its rows (live stream, short rows), the rate limit and the largest groups of a fast feed |
| [OpenAPI schema](openapi.md) | the OpenAPI 3.1 document of the REST API, how it is made and tested |
| [Configuration](configuration.md) | configuration file and flags, runtime control of receivers and destinations, save to the file |
| [Operations](operations.md) | installation on a laptop, Docker and Kubernetes, logs and metrics of the proxy |
| [Self-metrics](self-metrics.md) | the groups of the own metrics, how to turn them on and off, the new metrics |
| [Grafana dashboards](dashboards.md) | dashboards for the self-metrics, one row for each self-metric group, and their tests |
| [Decisions](decisions.md) | libraries, decisions |
| [Code quality](CODE-QUALITY.md), [Parity tests](parity-tests.md), [CI](ci.md), [Dependencies](DEPENDENCIES.md), [Releasing](RELEASING.md) | rules for code, the standalone and distributed parity tests, CI jobs and caches, dependency updates and releases |
