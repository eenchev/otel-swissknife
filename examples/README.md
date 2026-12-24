# Examples

| Example | Function |
|---|---|
| [basic-forward](basic-forward/config.yaml) | Sends all data to one backend. The exporters get the answer of the backend. |
| [fan-out](fan-out/config.yaml) | Sends all data to a primary backend and to mirrors. Reads a header value from the environment. |
| [load-test](load-test/config.yaml) | Sends load from the Composer load generator to a collector and through the proxy. [start.sh](load-test/start.sh) starts a run with the API. |
| [load-balancing](load-balancing/config.yaml) | Sends data to a pool of collectors. Gets the pool from a list or from DNS. Routes by trace ID. |
| [blackhole](blackhole/config.yaml) | Accepts all data and keeps it for inspection. Sends no data to a backend. |
| [transforms](transforms/config.yaml) | Changes and filters data with OTTL before the proxy forwards it. |
| [protocol-bridges](protocol-bridges/config.yaml) | Receives Zipkin, Jaeger (HTTP, gRPC and agent UDP) and Prometheus remote write, and forwards them as OTLP. |
| [kafka](kafka/config.yaml) | Reads OTLP from Kafka topics, forwards it to a backend and writes a copy to other Kafka topics. |
| [distributed](distributed/ingestor.yaml) | The distributed roles: an [ingestor](distributed/ingestor.yaml) that writes each request to the shared storage (S3) before it accepts it, an [analyzer](distributed/analyzer.yaml) that reads it, and [Main](distributed/main.yaml), the only UI and API. Helm values: [all roles](distributed/values.yaml), [AWS with IAM roles](distributed/values-aws.yaml), [ingestors on each node](distributed/values-daemonset.yaml), [Kafka as the durable log](distributed/values-kafka.yaml). |
| [opamp](opamp/config.yaml) | Runs the OpAMP server. The Agents page shows the Collectors and SDKs that connect, and sends remote configs and restarts. [supervisor.yaml](opamp/supervisor.yaml) is a supervisor config for it. |
| [opamp (client)](opamp/client.yaml) | Takes a part of the config from an OpAMP server ([docs](../docs/opamp-client.md)). [remote.yaml](opamp/remote.yaml) is a config that the server can send. |
| [arrow](arrow/config.yaml) | Receives OTel Arrow streams and sends a copy over OTel Arrow. The UI compares the Arrow size with the OTLP size of the same data. |
| [tail-sampling](tail-sampling/config.yaml) | Forwards a part of the traces with head and tail sampling. [policies.yaml](tail-sampling/policies.yaml) has policies to test with the pipeline simulation. |
| [profiles](profiles/config.yaml) | Receives OTLP profiles, sends them to a backend that accepts profiles, and captures the profiles that have a frame of one function. |
| [bundles](bundles/bundle.sh) | Exports a redacted capture bundle from one proxy and imports it into another proxy. |
| [contracts](contracts/checkout.yaml) | A telemetry contract with test fixtures. [run.sh](contracts/run.sh) runs a test command and checks its telemetry, [ci.sh](contracts/ci.sh) checks the telemetry of a test run through a proxy, and [github-actions.yml](contracts/github-actions.yml) uses the GitHub Action. [cart.yaml](contracts/cart.yaml) includes the shared rule pack [packs/http-server.yaml](contracts/packs/http-server.yaml). [semconv.yaml](contracts/semconv.yaml) checks the telemetry against the Weaver [registry](contracts/registry/checkout.yaml). [semconv-latest.yaml](contracts/semconv-latest.yaml) downloads the OpenTelemetry semantic conventions (with `-registry-download`). [json-logs.yaml](contracts/json-logs.yaml) warns about log bodies that are not JSON. |
| [collector-compatibility](collector-compatibility/collector.yaml) | A Collector config with release problems. [check.sh](collector-compatibility/check.sh) lists the Collector releases in the catalog and checks the config for one of them. |
| [capture-diff](capture-diff/diff.sh) | Compares the live tail before and after a time, for example a deploy: missing and new attributes, and changed cardinality. |
| [composer-steps](composer-steps/send.sh) | Sends a Composer template to one destination through a custom filter and transform, for this send only. |
| [pipeline-simulation](pipeline-simulation/simulate.sh) | Runs the live tails through a [draft pipeline](pipeline-simulation/draft.yaml) (filters, sampling, load balancing, batching, limits) and through the live one. Sends nothing. |
| [span-metrics](span-metrics/preview.sh) | Previews the metrics of the Collector spanmetrics connector on the traces live tail, with an extra dimension. [limits.sh](span-metrics/limits.sh) adds a cardinality limit, scope dimensions and the sampling method. |
| [limits](limits/config.yaml) | Flags data over the limits of Grafana Mimir and Loki before they reject it, and metrics with high cardinality. [alerts.yaml](limits/alerts.yaml) is the Prometheus alert. |
| [storage](storage/config.yaml) | Keeps captures across restarts in an S3-compatible bucket, with retention caps. |
| [mcp](mcp/mcp.yaml) | The MCP server as a sidecar, with clients of the read and the write role, basic auth and mTLS to the proxy. [config.yaml](mcp/config.yaml) is the proxy side, with HTTPS and mTLS on the UI. |
| [mcp/saml-keycloak](mcp/saml-keycloak/compose.yaml) | SAML sign-in for the MCP server: Keycloak does the SAML login and gives OAuth tokens with a role. `try.py` tests it. |
| [receiver-auth](receiver-auth/config.yaml) | Requires a bearer token, TLS and mTLS on the OTLP receivers, and allows browser apps of one origin (CORS). |
| [ui-auth](ui-auth/config.yaml) | Protects the UI and the API with OpenID Connect sign-in and basic auth. |
| [docker-compose](docker-compose/compose.yaml) | Full demonstration: telemetrygen sends data through OTEL SwissKnife to an OpenTelemetry Collector. Prometheus and Grafana show the self-metrics dashboards. |
| [kubernetes](kubernetes/values.yaml) | Helm values for one instance in front of a collector, for a troubleshooting session. Uses a Secret and a persistent volume. Other flavors: [SQLite](kubernetes/sqlite.yaml), [S3](kubernetes/s3.yaml), [Ingress](kubernetes/ingress.yaml), [Gateway API](kubernetes/gateway.yaml) and a [sidecar](kubernetes/sidecar.yaml) manifest. |
| [config.yaml](config.yaml) | All configuration sections in one file. Use it as a reference. |

## Run an example with the binary

```bash
otel-swissknife --config examples/basic-forward/config.yaml
```

## Run an example with Docker

1. Mount the configuration file in the container.
2. Set the UI listen address to `0.0.0.0:8080`. This makes the UI available outside the container.

```bash
docker run --rm -p 4317:4317 -p 4318:4318 -p 8080:8080 \
  -v "$PWD/examples/basic-forward/config.yaml:/etc/otel-swissknife/config.yaml:ro" \
  ghcr.io/eenchev/otel-swissknife:latest \
  --config=/etc/otel-swissknife/config.yaml --ui-listen=0.0.0.0:8080
```

## Configuration format

The configuration format is in [docs/configuration.md](../docs/configuration.md).

The tests load all examples (`internal/config/examples_test.go`). When the format changes, a test fails if an example is not correct.
