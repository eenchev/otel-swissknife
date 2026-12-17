<img src="docs/logo.svg" alt="otel-swissknife" width="104">

# otel-swissknife

[![CI](https://img.shields.io/github/actions/workflow/status/eenchev/otel-swissknife/ci.yml?branch=main&label=CI&logo=github)](https://github.com/eenchev/otel-swissknife/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/eenchev/otel-swissknife?filter=v*&label=release&color=fe7d37)](https://github.com/eenchev/otel-swissknife/releases)
[![Docker image](https://img.shields.io/github/v/release/eenchev/otel-swissknife?filter=v*&label=docker%20image&color=2496ed&logo=docker&logoColor=white)](https://github.com/eenchev/otel-swissknife/pkgs/container/otel-swissknife)
[![Helm chart](https://img.shields.io/badge/dynamic/yaml?url=https%3A%2F%2Fraw.githubusercontent.com%2Feenchev%2Fotel-swissknife%2Fmain%2Fcharts%2Fotel-swissknife%2FChart.yaml&query=%24.version&prefix=v&label=helm%20chart&color=0f1689&logo=helm&logoColor=white)](https://github.com/eenchev/otel-swissknife/pkgs/container/charts%2Fotel-swissknife)
[![Go](https://img.shields.io/github/go-mod/go-version/eenchev/otel-swissknife?logo=go&logoColor=white)](go.mod)
[![Artifact Hub](https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/otel-swissknife)](https://artifacthub.io/packages/search?repo=otel-swissknife)
[![Demo](https://img.shields.io/badge/demo-live-f5b83d)](https://otel-swissknife.evgeni.dev)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

**Purpose:** See and test the OTLP telemetry that goes from your applications to your backends.

otel-swissknife is a proxy for OTLP troubleshooting. Set your exporters to send data to the proxy. The proxy sends all data, with no changes, to one or more backends. A web UI shows the data that goes through the proxy and the answers from the backends.

otel-swissknife is for tests and troubleshooting only. It always runs as one instance. It is not a distributed tool or a permanent production component.

**Demo:** See the UI with synthetic data at <https://otel-swissknife.evgeni.dev>. See [Demo](docs/demo.md).

## How it works

```mermaid
flowchart LR
  A[Your applications<br/>and collectors] -->|OTLP| S[otel-swissknife]
  S -->|same data, no changes| B[Your backends]
  S --> U[Web UI:<br/>see, capture, test]
```

1. Your exporters send OTLP to otel-swissknife, not directly to the backend.
2. otel-swissknife sends the same data to your backends and gives their answers back to the exporters.
3. While the data goes through, the web UI shows it. You can capture data, examine it, change it and send it again.

For the detailed component diagram, see [Architecture](docs/architecture.md).

## Features

- **Transparent**: The client gets the real answer from the primary backend. Forwarding does not wait for the UI or for capture. See [Forwarding](docs/forwarding.md).
- **Debug screens for each signal**: The traces, metrics, logs and profiles screens show the live throughput and the result of each request. See [Architecture](docs/architecture.md).
- **Profiles**: Receive, forward and capture the development OTLP profiles signal. Filter by function, and see the hot functions. See [Profiles](docs/profiles.md).
- **Capture**: Filters select data by type and by attribute. Sampling decreases the quantity of data. You can examine the captured data in the UI. See [Capture](docs/capture.md).
- **Capture diff**: Compare two captures, or the data before and after a deploy. See missing and new attributes and changed cardinality. See [Capture diff](docs/capture-diff.md).
- **Capture bundles**: Export a capture as one file with stats and with sensitive values masked. Attach it to a bug report, and import it in another proxy to see the items again. See [Capture bundles](docs/bundles.md).
- **Edit, resend and compose**: Change captured data, or make a custom OTLP request, and send it to a backend. See [Edit, resend and compose](docs/resend-and-composer.md).
- **Checks**: The proxy finds a missing `service.name`, incorrect attribute types, and deprecated or non-standard names in the live data. See [Checks](docs/checks.md).
- **Backend limits**: Set the limits of your backend (request size, attribute length, attribute and label count, log body size). The proxy shows the data over a limit before the backend rejects it. See [Backend limits](docs/limits.md).
- **Sampling**: Optional head sampling (a percentage of traces) and tail sampling (Collector `tail_sampling` policies) of the forwarded traces. See [Sampling](docs/sampling.md).
- **Tail-sampling simulator**: Run the policies of the Collector `tail_sampling` processor on captured traces. See which traces the Collector would keep, and why. See [Tail-sampling simulator](docs/tail-sampling.md).
- **Span-metrics preview**: See the calls, errors and durations that the Collector `spanmetrics` connector makes from captured spans, the series count and the connector YAML. See [Span-metrics preview](docs/span-metrics.md).
- **Clock-skew detector**: Find the services that send data with a time in the future, or much older than its arrival. See [Clock-skew detector](docs/clock-skew.md).
- **Pipeline map**: See a live map of which services send what, through which sender, to which receiver and destination. See [Pipeline map](docs/pipeline-map.md).
- **Duplicate detector**: Find the services that send the same spans, logs or data points more than one time, for example from two exporters or retries. See [Duplicate detector](docs/duplicates.md).
- **PII scanner**: Find e-mail addresses, card numbers, tokens, keys and other secrets in the data, and add a redact step with one click. See [PII scanner](docs/pii.md).
- **Cardinality explorer**: Find the metric attributes that cause too many series, and see their top values. See [Cardinality explorer](docs/cardinality.md).
- **Trace view**: A waterfall for each trace shows the related logs and the metric exemplars that refer to the trace. See [Trace view](docs/trace-view.md).
- **Protocol bridges**: The proxy accepts Zipkin, Jaeger (HTTP, gRPC and the UDP agent) and Prometheus remote write 1.0 and 2.0 (with native histograms), and changes the data to OTLP. See [Protocol bridges](docs/protocol-bridges.md).
- **Transforms and filters**: Change and filter data with OTTL before the proxy forwards it. Test the steps on captured items before you apply them. See [Transforms and filters](docs/transforms-and-filters.md).
- **MCP server**: `otel-swissknife-mcp` gives an AI agent tools to examine and change the proxy: stats, captures, traces, lint, replay, the OpenAPI schema and more. It has a read-only mode, bearer tokens, and optional basic auth and mTLS to the proxy. It runs as a sidecar. See [MCP server](docs/mcp.md).
- **HTTPS and mTLS for the UI and the API**: Set `ui.tls` to serve the UI and the API over HTTPS. Clients can need a certificate. See [MCP server](docs/mcp.md#mcp-server-to-the-proxy).
- **Credentials from variables and files**: Every value of the config can come from `${env:VAR}` or `${file:/path}`, for example tokens, passwords and TLS. The saved config keeps the references. See [Credentials](docs/credentials.md).
- **Code editors**: The editors of the Composer, Transforms, Collector, tail sampling and Agents color the syntax (JSON, YAML, OTTL) and have a Format button. See [Code editors](docs/code-editors.md).
- **Collector config generator**: Turn the live settings into a ready Collector config, with notes and lint findings. See [Collector config generator](docs/collector-config-generator.md).
- **Collector config lint**: Paste a Collector config on the Collector page and see errors (red) and deprecated syntax (yellow) as you type, with OTTL checks. See [Collector lint](docs/collector-lint.md).
- **Load generator**: Send a composed request again and again at a set rate, with workers, for a duration or a number of requests, to a destination or through the proxy. See [Load generator](docs/load-generator.md).
- **Record and replay**: Send a capture again, from memory or from the store, at a set speed or rate, with new timestamps and ids, and in a loop. See [Replay](docs/replay.md).
- **Config reload and endpoint lock**: Addresses and credentials come only from the config file. Reload it with SIGHUP or an optional HTTP endpoint. See [Config reload](docs/config-reload.md).
- **Capture storage**: Keep captures across restarts in files, in SQLite or in an S3-compatible bucket. See [Capture storage](docs/storage.md).
- **Storage retention**: Captures on disk have a cap by age and by size (default 7 days and 1 GiB). See [Storage retention](docs/retention.md).
- **Connection test**: Check DNS, TCP, TLS and mTLS, and the bearer token or API key of a destination, with an explanation of each failure. See [Connection test](docs/connection-test.md).
- **Kafka**: Read OTLP from Kafka topics and write OTLP to Kafka topics, in the format of the Collector (`otlp_proto` or `otlp_json`). See [Kafka](docs/kafka.md).
- **OpAMP agents**: An optional OpAMP server. See the Collectors and SDKs that connect, with their health and effective config. Send a remote config or a restart to an agent that accepts it. See [OpAMP agents](docs/opamp.md).
- **OTel Arrow**: An optional OTel Arrow receiver and an optional Arrow destination, with the Arrow size and the OTLP size of the same data side by side. See [OTel Arrow](docs/arrow.md).
- **UI sign-in**: Optional basic auth and OpenID Connect sign-in for the UI and the API. See [UI sign-in](docs/ui-auth.md).
- **OpenAPI schema**: The proxy serves an OpenAPI 3.1 document of its REST API at `/api/v1/openapi.json`. Tests keep it in step with the code. See [OpenAPI schema](docs/openapi.md).
- **Security**: Localhost by default, guards against DNS rebinding and cross-site requests, a strict Content-Security-Policy, secrets redacted everywhere. See [Security](docs/security.md).
- **Destination stats**: Optional p50, p95 and p99 of the send latency, the payload size and the items per request for each destination. You can also export them in the self-metrics. See [Destination stats](docs/destination-stats.md).
- **Grafana dashboards**: Dashboards for the self-metrics, with one row for each feature area. See [Grafana dashboards](docs/dashboards.md).
- **Compression and batching**: Optional gzip, zstd or snappy compression and optional batching for each destination. Each request shows the answer of each backend for its batch. See [Compression and batching](docs/batching.md).
- **Fault injection**: Add latency, errors, timeouts or partial success to a destination. Use this to test the retries of an exporter. See [Fault injection](docs/fault-injection.md).
- **Runs in many environments**: Use one binary, Docker, a Kubernetes sidecar or a Kubernetes Deployment with one replica. See [Operations](docs/operations.md).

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
4. To make test traffic, run `go run ./cmd/otlpgen`.

For example configuration files (forward, fan-out, load balancing, black hole, Docker Compose, Helm), see [examples/](examples/README.md). To see all flags, use `--help`.

The UI uses Preact and TypeScript. The source is in [web/](web/). The built UI in `web/dist` is in the repository and in the binary, thus `go build` does not need Node. If you change `web/src`, run `make web-build`.

## Docs

For the full documentation index, see [docs/DESIGN.md](docs/DESIGN.md). For the release procedure, see [docs/RELEASING.md](docs/RELEASING.md).
