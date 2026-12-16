<img src="docs/logo.svg" alt="otel-swissknife" width="104">

# otel-swissknife

[![CI](https://img.shields.io/github/actions/workflow/status/eenchev/otel-swissknife/ci.yml?branch=main&label=CI&logo=github)](https://github.com/eenchev/otel-swissknife/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/eenchev/otel-swissknife?filter=v*&label=release&color=fe7d37)](https://github.com/eenchev/otel-swissknife/releases)
[![Docker image](https://img.shields.io/github/v/release/eenchev/otel-swissknife?filter=v*&label=docker%20image&color=2496ed&logo=docker&logoColor=white)](https://github.com/eenchev/otel-swissknife/pkgs/container/otel-swissknife)
[![Helm chart](https://img.shields.io/badge/dynamic/yaml?url=https%3A%2F%2Fraw.githubusercontent.com%2Feenchev%2Fotel-swissknife%2Fmain%2Fcharts%2Fotel-swissknife%2FChart.yaml&query=%24.version&prefix=v&label=helm%20chart&color=0f1689&logo=helm&logoColor=white)](https://github.com/eenchev/otel-swissknife/pkgs/container/charts%2Fotel-swissknife)
[![Go](https://img.shields.io/github/go-mod/go-version/eenchev/otel-swissknife?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

An OTLP troubleshooting proxy. Point your exporters at it, and it forwards everything unchanged to one or more backends, while a web UI shows what passes through and what the backends answer.

## Architecture

```mermaid
flowchart LR
  E[Exporters<br/>SDKs, collectors] -->|OTLP gRPC :4317<br/>HTTP :4318| R[Receivers]
  R --> P[Pipeline]
  P -->|original bytes| F[Forwarder<br/>primary + mirrors,<br/>load balancing]
  F --> B1[Backend A]
  F --> B2[Backend B]
  P -.->|side tap, never blocks| S[Stats]
  P -.-> C[Capture<br/>filters + sampling]
  C --> M[(Memory store<br/>optional disk)]
  S & M & F --> U[Web UI + API :8080]
  U -->|edit, resend, compose| F
```

- **Transparent**: the client gets the primary backend's real answer; the hot path never waits on the UI or capture. See [Forwarding](docs/forwarding.md).
- **Debug per signal**: traces, metrics and logs screens with live throughput and every request's outcome. See [Architecture](docs/architecture.md).
- **Capture**: filters by type and attributes, with sampling, browsable in the UI. See [Capture](docs/capture.md).
- **Edit, resend, compose**: change captured data or build custom OTLP and send it to a backend. See [Edit, resend and compose](docs/resend-and-composer.md).
- **Checks**: flags a missing `service.name`, wrong attribute types and deprecated or non-standard names as data passes. See [Checks](docs/checks.md).
- **Cardinality explorer**: see which metric attributes make series explode, with their top values. See [Cardinality explorer](docs/cardinality.md).
- **Trace view**: a waterfall per trace, with its logs and the metric exemplars that point to it, and links between them. See [Trace view](docs/trace-view.md).
- **Protocol bridges**: accepts Zipkin, Jaeger (HTTP, gRPC and the UDP agent) and Prometheus remote write 1.0 and 2.0 (with native histograms), converted to OTLP. See [Protocol bridges](docs/protocol-bridges.md).
- **Fault injection**: add latency, errors, timeouts or partial success per destination to test exporter retries. See [Fault injection](docs/fault-injection.md).
- **Runs anywhere**: one binary, Docker, Kubernetes sidecar or gateway. See [Operations](docs/operations.md).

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

```bash
go run ./cmd/otel-swissknife --forward grpc://localhost:14317
```

Point exporters at `localhost:4317` (gRPC) or `http://localhost:4318` (HTTP) and open http://127.0.0.1:8080. For test traffic, run `go run ./cmd/otlpgen`. For example configuration files (forward, fan-out, load balancing, black hole, Docker Compose, Helm), refer to [examples/](examples/README.md). For a list of the flags, use `--help`.

The UI is Preact + TypeScript in [web/](web/); its build in `web/dist` is committed and embedded, so `go build` needs no Node. After changing `web/src`, run `make web-build`.

## Docs

Full design index: [docs/DESIGN.md](docs/DESIGN.md). Releasing: [docs/RELEASING.md](docs/RELEASING.md).
