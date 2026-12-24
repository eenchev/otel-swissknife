<h1 align="center">OTEL SwissKnife <img src="docs/logo.svg" alt="" width="44" align="top"></h1>

<p align="center">
  <a href="https://github.com/eenchev/otel-swissknife/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/eenchev/otel-swissknife/ci.yml?branch=main&label=CI&logo=github"></a>
  <a href="https://github.com/eenchev/otel-swissknife/releases"><img alt="Release" src="https://img.shields.io/github/v/release/eenchev/otel-swissknife?filter=v*&label=release&color=fe7d37"></a>
  <a href="https://github.com/eenchev/otel-swissknife/pkgs/container/otel-swissknife"><img alt="Docker image" src="https://img.shields.io/github/v/release/eenchev/otel-swissknife?filter=v*&label=docker%20image&color=2496ed&logo=docker&logoColor=white"></a>
  <a href="https://github.com/eenchev/otel-swissknife/pkgs/container/charts%2Fotel-swissknife"><img alt="Helm chart" src="https://img.shields.io/badge/dynamic/yaml?url=https%3A%2F%2Fraw.githubusercontent.com%2Feenchev%2Fotel-swissknife%2Fmain%2Fcharts%2Fotel-swissknife%2FChart.yaml&query=%24.version&prefix=v&label=helm%20chart&color=0f1689&logo=helm&logoColor=white"></a>
  <a href="go.mod"><img alt="Go" src="https://img.shields.io/github/go-mod/go-version/eenchev/otel-swissknife?logo=go&logoColor=white"></a>
  <a href="https://artifacthub.io/packages/search?repo=otel-swissknife"><img alt="Artifact Hub" src="https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/otel-swissknife"></a>
  <a href="https://standalone.otel-swissknife.interesting.services"><img alt="Demo" src="https://img.shields.io/badge/demo-live-f5b83d"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<h3 align="center">See and test the OTLP telemetry that goes from your applications to your backends.<br>Or ask your AI assistant about it through the built-in MCP server.</h3>

![OTEL SwissKnife showcase: overview, traces, logs, metrics, profiles, insights, transforms, destinations, OpAMP agents, Composer and MCP](docs/showcase.gif)

<p align="center"><b>Try the live demos with synthetic data: <a href="https://standalone.otel-swissknife.interesting.services">standalone</a> for quick troubleshooting, or <a href="https://distributed.otel-swissknife.interesting.services">distributed</a> for continuous monitoring at scale.</b></p>

OTEL SwissKnife is a proxy for OTLP troubleshooting. Set your exporters to send data to the proxy. The proxy sends all data, with no changes, to one or more backends. A web UI shows the data that goes through the proxy and the answers from the backends.

OTEL SwissKnife is for tests and troubleshooting. By default it runs as one instance and needs no other infrastructure. An optional [distributed setup](docs/roles.md) splits the proxy into roles that share only an object storage: ingestors store each request before they accept it, analyzers inspect it, and one Main shows everything.

## How it works

```mermaid
%%{init: {"theme": "base", "look": "classic", "themeVariables": {"fontFamily": "-apple-system, BlinkMacSystemFont, Segoe UI, Helvetica, Arial, sans-serif", "fontSize": "14px", "primaryColor": "#76839014", "primaryTextColor": "#768390", "primaryBorderColor": "#768390", "lineColor": "#768390", "textColor": "#768390", "edgeLabelBackground": "#00000000"}, "themeCSS": ".labelBkg, .edgeLabel, .edgeLabel p { background-color: transparent !important; } .edgeLabel p { color: #768390 !important; font-size: 13px; } .edgeLabels foreignObject { overflow: visible; } .edgeLabels .labelBkg { transform: translateY(-12px); }", "flowchart": {"curve": "basis", "nodeSpacing": 36, "rankSpacing": 64, "padding": 14}}}%%
flowchart LR
  A("Your applications<br/>and collectors") -- "OTLP" --> S("OTEL SwissKnife")
  S -- "same data, no changes" --> B("Your backends")
  S --> U("Web UI<br/>see, capture, test")
  classDef core fill:#e0823d,stroke:#e0823d,color:#ffffff,font-weight:600
  class S core
  linkStyle default stroke-width:1.25px
```

1. Your exporters send OTLP to OTEL SwissKnife, not directly to the backend.
2. OTEL SwissKnife sends the same data to your backends and gives their answers back to the exporters.
3. While the data goes through, the web UI shows it. You can capture data, examine it, change it and send it again.

For the detailed component diagram, see [Architecture](docs/architecture.md).

## Features

The proxy sends all data to your backends with no changes, and the client gets the real answer of the primary backend ([forwarding](docs/forwarding.md)). On top of that:

**See the data**

- [Live screens](docs/ui-and-api.md) for traces, metrics, logs and [profiles](docs/profiles.md), each with a [rate chart](docs/rate-chart.md) of errors, drops and events, and a [live item list](docs/item-feed.md) that stays fast at high rates
- [Pipeline map](docs/pipeline-map.md): which service sends what, through which sender and receiver, to which destination. A [custom service attribute](docs/service-attributes.md) helps when apps do not set `service.name`
- [Capture](docs/capture.md) by type and attribute, with [storage](docs/storage.md), [raw retention](docs/retention.md) and a [stats history](docs/stats-history.md) that keeps the rates for weeks after the raw items expire
- [Trace view](docs/trace-view.md) with a service map, the related logs and exemplars

**Find problems**

- [Checks](docs/checks.md) and [backend limits](docs/limits.md): missing `service.name`, wrong types, data over a limit, high cardinality
- [PII scanner](docs/pii.md), [duplicate detector](docs/duplicates.md), [clock-skew detector](docs/clock-skew.md), [cardinality explorer](docs/cardinality.md)
- [Capture diff](docs/capture-diff.md): compare before and after a deploy
- [Telemetry contracts](docs/contracts.md): rules for your telemetry, checked in CI with a non-zero exit code
- [Compare destinations](docs/compare-destinations.md): send the same items to several backends and compare their answers
- [Connection test](docs/connection-test.md) and [destination stats](docs/destination-stats.md)

**Test and send**

- [Edit, resend and compose](docs/resend-and-composer.md) OTLP requests, in [code editors](docs/code-editors.md) that color and format
- [Load generator](docs/load-generator.md) and [replay](docs/replay.md) of captures
- [Fault injection](docs/fault-injection.md): latency, errors, timeouts, partial success
- [Capture bundles](docs/bundles.md) to share in a bug report

**Shape the flow**

- [Transforms and filters](docs/transforms-and-filters.md) with OTTL, tested on captured items
- [Sampling](docs/sampling.md), [tail-sampling policies](docs/tail-sampling.md), [span-metrics preview](docs/span-metrics.md)
- [Pipeline simulation](docs/pipeline-simulation.md): run a draft pipeline on captured data and compare it with the live one, with no data sent
- [Compression and batching](docs/batching.md) for each destination

**Work with the Collector and other protocols**

- [Collector config generator](docs/collector-config-generator.md), [lint](docs/collector-lint.md) and [compatibility per release](docs/collector-compatibility.md)
- [Protocol bridges](docs/protocol-bridges.md): Zipkin, Jaeger, Prometheus remote write
- [Kafka](docs/kafka.md), [OTel Arrow](docs/arrow.md), [OpAMP agents](docs/opamp.md), and opt-in [config from an OpAMP server](docs/opamp-client.md)
- [Runtime roles](docs/roles.md): `standalone` (default, complete), or the distributed `main`, `ingestor` and `analyzer` that communicate only through shared storage (S3); Main can be [highly available](docs/high-availability.md)
- [Distributed ingestion](docs/ingest.md): all receivers feed one versioned ingress event to the shared-storage archive before a request is accepted, with the original payload, the OTLP data and the source identity
- [Kafka log](docs/kafka-log.md): an optional Kafka topic as the durable log between the ingestors and the analyzers, for a higher rate
- [Analyzer processing](docs/analyzer.md) (leases, checkpoints, compaction, retention) and [cluster status](docs/cluster.md) (the status of each process in Main, and the traffic, findings and pipeline of the other processes)

**Run it safely**

- [Security](docs/security.md): localhost by default, secrets redacted, [UI sign-in](docs/ui-auth.md), [receiver tokens, TLS and CORS](docs/receiver-auth.md), [HTTPS and mTLS](docs/mcp.md#mcp-server-to-the-proxy)
- [Config reload](docs/config-reload.md), [credentials from variables and files](docs/credentials.md)
- [MCP server](docs/mcp.md) for AI agents, with [read and write roles](docs/mcp-roles.md), [OpenAPI schema](docs/openapi.md), [Grafana dashboards](docs/dashboards.md)
- [One binary, Docker or Kubernetes](docs/operations.md), a [health page](docs/health.md) of the tool itself, [OTLP conformance](docs/conformance.md) tested against several Collector versions

## Quick start

### Docker

```bash
docker run --rm -p 4317:4317 -p 4318:4318 -p 8080:8080 \
  ghcr.io/eenchev/otel-swissknife:latest \
  --forward grpc://host.docker.internal:14317 --ui-listen=0.0.0.0:8080
```

- To keep all data for inspection and send no data to a backend, remove `--forward`.
- To use a configuration file, add `-v $PWD/config.yaml:/etc/otel-swissknife/config.yaml:ro` and `--config=/etc/otel-swissknife/config.yaml`.
- To see a full demonstration with test data and a collector, run `docker compose -f examples/docker-compose/compose.yaml up`.
- To install on Kubernetes, use the Helm chart: `helm install otel-swissknife oci://ghcr.io/eenchev/charts/otel-swissknife`.

### From source

1. Start the proxy:

   ```bash
   go run ./cmd/otel-swissknife --forward grpc://localhost:14317
   ```

2. Set your exporters to send to `localhost:4317` (gRPC) or `http://localhost:4318` (HTTP).
3. Open http://127.0.0.1:8080.
4. To produce test traffic, run `otel-swissknife loadgen` (`-signals traces,metrics,logs,profiles`, `-rate`, `-duration`).

For example configuration files (forward, fan-out, load balancing, black hole, Docker Compose, Helm), see [examples/](examples/README.md). To see all flags, use `--help`.

The UI uses Preact and TypeScript. The source is in [web/](web/). The binary embeds the built UI. Git does not keep the build: `make build` builds the UI (Node) and then the binary. A plain `go build` gives a binary without the UI.

## Docs

For the full documentation index, see [docs/DESIGN.md](docs/DESIGN.md). For the release procedure, see [docs/RELEASING.md](docs/RELEASING.md).
