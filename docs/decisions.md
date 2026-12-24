# Libraries and decisions

## Libraries

| Function | Library |
|---|---|
| OTLP data model, protobuf encoding and decoding, gRPC service stubs | `go.opentelemetry.io/proto/otlp` and `google.golang.org/protobuf` (`protojson` for OTLP JSON) |
| gRPC | `google.golang.org/grpc` |
| HTTP server and router | standard library `net/http` (`ServeMux` patterns) |
| Configuration | `go.yaml.in/yaml/v3` |
| Logs | standard library `log/slog`. The optional OTLP export is in `internal/selftel`. |
| Metrics of the proxy | own code in `internal/selftel`: Prometheus text and OTLP push |
| Compression | standard library `compress/gzip`, `klauspost/compress` |
| OTTL transforms and filters, Collector config lint | `opentelemetry-collector-contrib/pkg/ottl` and `go.opentelemetry.io/collector/pdata` |
| Kafka | `twmb/franz-go` (`kfake` in tests) |
| OTel Arrow receiver and destination | `open-telemetry/otel-arrow/go` and `go.opentelemetry.io/collector/pdata`, only in `internal/arrow` |
| OpAMP server | `open-telemetry/opamp-go` (the `server` package, and the `client` package for the opt-in client) |
| Capture storage | `modernc.org/sqlite` (no CGO), `minio/minio-go` (`gofakes3` in tests) |
| UI sign-in | `coreos/go-oidc`, `golang.org/x/oauth2`, `golang.org/x/crypto` (bcrypt) |
| MCP server | `modelcontextprotocol/go-sdk`, `google/jsonschema-go` |
| Tests | standard library `testing` |
| Front end | Preact, TypeScript and Vite. The charts are own SVG code. |

[Dependencies](DEPENDENCIES.md) tells how the dependencies get updates. The image, CI and releases build with the Go version in `GO_VERSION` in the `Dockerfile`. The `go` directive in `go.mod` is the oldest Go version that the module supports.

Options that were examined for the data path:

| Option | Advantages | Disadvantages |
|---|---|---|
| **Raw OTLP protos, grpc and net/http (selected)** | Small binary, byte-exact pass-through, full control of answer codes and headers, few dependencies | We must write the receivers, the queue and the retry logic |
| Collector `pdata`, `otlpreceiver` and `otlpexporter` | Retry and queue logic that is already tested | Many dependencies, encodes each request again, hides the raw bytes and headers |
| Collector processor | Runs in existing Collectors | Needs a custom build; the UI and the store are not a good fit |

`pdata` is used only where OTTL needs it: in the transforms and filters, and in their test on captured items. The OTel Arrow library also needs it: `internal/arrow` changes Arrow batches to OTLP bytes and back. The forward path keeps the raw protos.

## Decisions

Decisions (Evgeni):

- The proxy is a standalone troubleshooting tool, not a Collector distribution. It uses the raw OTLP protos, not `pdata`, on the forward path.
- The proxy is for tests and troubleshooting only. By default it runs as one replica, and the standalone mode of the Helm chart deploys exactly one replica.
- Decided (Evgeni, 2026-12-21): an opt-in distributed ingestion mode. All receivers feed one versioned ingress event to an internal Kafka before a request is accepted; workers archive and inspect the stream. Standalone stays the default and needs no Kafka. See [distributed ingestion](ingest.md).
- Decided (Evgeni, 2026-12-21): shared storage replaces the internal Kafka as the only internal communication of a distributed deployment, with four roles (`standalone`, `main`, `ingestor`, `analyzer`). Standalone stays complete and needs no infrastructure. The first step adds the storage contracts only. See [shared storage](shared-storage.md).
- Decided (Evgeni, 2026-12-21): the internal Kafka bus is removed with no compatibility. `role` selects the role, and each role starts only its own components: the `ingestor` and `analyzer` roles never start the UI, the API or OpAMP, and refuse their settings. See [roles](roles.md).
- Decided (Evgeni, 2026-12-23): Kafka can be the durable log between the ingestors and the analyzers, for a setup with millions of items each second. The shared storage stays the archive and keeps the state. There is one processing path: the analyzers read the topic, process it and write the archive. It is a setting: a setup without Kafka keeps the shared storage as its log. See [Kafka log](kafka-log.md).
- Decided (Evgeni, 2026-12-22): Main can run as more than one replica with a leader election, also with two replicas and with no split brain. The leader holds a lease in the shared storage, taken with a conditional write. The peer checks of Prometheus Universal Exporter were not used, because separated peers each get a leader; its timing settings were kept. See [high availability](high-availability.md).
- Decided (Evgeni, 2026-12-22): SwissKnife can get a part of its config from an OpAMP server, as an opt-in client with no protocol extension. The remote config has the format of the config file. A Collector config is refused and not translated, because SwissKnife does not support all Collector components. Addresses, credentials, TLS and storage stay in the config file. In a cluster, only the Main that leads is an agent. See [OpAMP client](opamp-client.md).
- Captures are in memory. Persistence in a store is optional.
- The proxy runs on a laptop, in Docker, as a Kubernetes sidecar and as a Kubernetes Deployment.
- Clients see the real answer of the backend (the primary destination). By default, the exporter of the client does the retries of the primary.
- Receivers and destinations come from the configuration file. In the UI, you can change all settings except the identity (address and credentials), and save them back to the file, with a button or with autosave (off by default). The configuration reloads on SIGHUP or with an optional HTTP endpoint. The only destination that you can add at runtime is a black hole.
- Resend, the Composer, replay and the load generator send only to configured destinations and black holes. By default, they send to one destination.
- Secrets stay redacted in the UI, the API and the saved configuration.
- The MCP server is a separate binary with read and write tools. The write tools can be disabled. It uses tokens, and optionally basic auth and mTLS to the proxy.
- The UI uses Preact, with a dark, light or auto theme.
- Simplicity (KISS), tests and the "never the limit" speed are [requirements](requirements.md).
- All documents use ASD-STE100 Simplified Technical English. Each new feature updates its documents, its examples and the Grafana dashboards in `dashboards/` in the same change.
