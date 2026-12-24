# Runtime roles

One binary has four roles. `role` sets the role. A role change needs a restart.

```yaml
role: standalone   # standalone | main | ingestor | analyzer
```

| Role | Receivers | Forwards | Analyzes, captures | UI and API | Shared storage |
|---|---|---|---|---|---|
| `standalone` (default) | yes | yes | yes | yes | no |
| `main` | no | no | no | yes: the only operator UI and API | yes |
| `ingestor` | yes | yes | no | no | yes: writes the ingress archive |
| `analyzer` | no | no | yes | no | yes: reads the ingress archive |

- **standalone** is the complete app in one process. It needs no external infrastructure. It is the first-class mode for a laptop, a sidecar, Docker and Kubernetes.
- **main** serves the UI and the API of a distributed setup. It does not receive, forward or analyze telemetry. The data plane does not need it: the ingestors and the analyzers continue to work when Main is down. Main can run as [more than one replica](high-availability.md): one leads, the others wait to take over.
- **ingestor** receives telemetry, forwards it to the destinations, and writes each request to the shared storage before it accepts the request ([distributed ingestion](ingest.md)).
- **analyzer** reads the ingress archive, and captures and inspects the telemetry ([analyzer processing](analyzer.md)).

The roles communicate only through the shared storage ([shared storage](shared-storage.md)). For more throughput, a Kafka topic can carry the events from the ingestors to the analyzers ([Kafka log](kafka-log.md), optional). No role calls the HTTP endpoints of another role. The other executable, `otel-swissknife-mcp`, connects only to the API of Main (or of a standalone process).

Each distributed process publishes its status to the shared storage, and Main shows the status of all processes ([cluster status](cluster.md)).

Main has the Cluster page, the cluster API and the MCP tools. The other pages of Main show the data of the other processes: the traffic and the requests of the ingestors, the findings of the analyzers, and the pipeline of each ingestor. The transforms, the sampling and the answer mode can be changed there for all ingestors ([pipeline on Main](cluster.md#pipeline-on-main)). **Send a sample** on Main sends through an ingestor ([cluster status](cluster.md#traffic-on-main)). Main owns the capture definitions. The analyzers apply them, and Main shows the items that the analyzers saved ([capture definitions](cluster.md#capture-definitions)).

## Shared storage

The `main`, `ingestor` and `analyzer` roles need `shared_storage`. The `standalone` role refuses it.

```yaml
role: ingestor
shared_storage:
  type: s3                # s3 | file
  partitions: 8           # 1 to 1024; the first process writes the layout
  s3:
    endpoint: minio:9000
    bucket: otel-swissknife
    prefix: shared/
    access_key: osk-ingestor
    secret_key: ${S3_SECRET_KEY}
```

To encrypt the shared storage, set one or both:

```yaml
role: analyzer
shared_storage:
  type: s3
  encryption:
    key: ${S3_DATA_KEY}  # AES-256-GCM before upload; base64, 32 bytes; the same in all roles
    # previous_keys: []  # decrypt only, for a key rotation
    # allow_plaintext: false
  s3:
    bucket: otel-swissknife
    sse: aws:kms                  # server-side: AES256 or aws:kms
    sse_kms_key_id: alias/osk
```

`encryption.key` encrypts every object (segments, manifests, payloads, leases, checkpoints, status snapshots) with the same format and key rules as the [capture store](storage.md#encryption). All roles of a setup need the same key. Put a new key in `encryption.key` and the old key in `encryption.previous_keys` to rotate: old objects stay readable. `sse` uses the encryption of the S3 server. The UI, the API and the logs show the keys as `<redacted>`.

Use `type: file` with `dir` only for tests and development: all processes must see the same folder. SQLite is never shared storage. A process with `type: file` logs a warning at start. Give each role its own S3 credentials with the least privilege (see [shared storage](shared-storage.md#security)).

## Capture store

In the distributed roles, the captures and the stats history are in `shared_storage`. You do not set a capture store:

- `captures/v1/<tenant>/<capture>/<instance_id>/<boot_id>/`: the captured items. Each analyzer writes only its own partitions, and Main reads all of them. They are apart from the ingress archive (`ingress/v1/`), thus a bucket lifecycle rule can treat them differently.
- `stats/v1/<tenant>/<role>/<instance_id>/`: the stats history of each process.

An analyzer saves all its captures, also the ones without `persist: true`, before it moves a checkpoint ([analyzer](analyzer.md#delivery-guarantee)). There is no fallback to the memory.

The retentions are separate: `storage.raw` (`max_age`, `max_size`) caps the captured items, and `analyzer.retention.max_age` caps the raw archive. `storage.stats` sets the stats history. `storage.data_dir` keeps only the instance id (`<data_dir>/instance-id`). The distributed roles refuse `storage.type`, `storage.s3`, `storage.sqlite_path` and the `storage` encryption settings: `shared_storage.encryption.key` encrypts the captures too. The standalone role keeps its own capture store ([storage](storage.md)).

## Settings that each role accepts

The proxy refuses a setting that the role does not use. It does not ignore it.

| Section | standalone | main | ingestor | analyzer |
|---|---|---|---|---|
| `receivers` | yes | no | yes | no |
| `destinations` | yes | no | yes | no |
| `captures` | yes | yes | no | no (from Main) |
| `ui`, `config_file` (autosave, reload endpoint) | yes | yes | no | no |
| `opamp` (server and [client](opamp-client.md)) | yes | yes | no | no |
| `ingest` | no | no | yes | no |
| `analyzer` | no | no | no | yes |
| `shared_storage`, `kafka_log`, `cluster` | no | yes | yes | yes |

The default receivers (OTLP/gRPC on 4317, OTLP/HTTP on 4318) are on only in the `standalone` and `ingestor` roles. In the `main` and `analyzer` roles, the receivers stay off, also when the UI tries to start one.

## Health and metrics of the headless roles

The `ingestor` and `analyzer` roles have no UI port. They serve only `/livez`, `/readyz` and the Prometheus metrics, on a separate listener:

```yaml
telemetry:
  metrics:
    prometheus:
      listen: 0.0.0.0:9464   # the default of the headless roles
      path: /metrics
      # enabled: false       # no metrics; /livez and /readyz stay
```

The metrics listener has no UI routes. The metrics have no secrets and no telemetry payloads. By default, the listener has no authentication. To protect it, set `auth` (bearer tokens or basic auth) and `tls` (HTTPS and mTLS) below `prometheus`: see [Authentication of the metrics path](self-metrics.md#authentication-of-the-metrics-path). `/livez` and `/readyz` stay open for the probes.

The headless roles export only the metrics of their own health. Main exports the metrics of the telemetry that they handle, with the label `instance_id` ([Pipeline metrics on Main](self-metrics.md#pipeline-metrics-on-main)).

Each log line of a distributed process has `process_role` and `process_instance`. `telemetry.logs` sets the level and the format (text or JSON) of each role, and Main can change them ([Own logs and metrics of each process](cluster.md#own-logs-and-metrics-of-each-process)).

In the `standalone` and `main` roles, `listen` is optional. When it is set, the metrics move from the UI port to this listener. `/livez` and `/readyz` are on both.

`otel_swissknife_role{role="..."}` is 1 for the role of the process. Each role has its own Grafana dashboard in `dashboards/distributed/`, with only the rows of the metric groups that the role has ([Grafana dashboards](dashboards.md)). `telemetry.metrics.groups` turns the groups on and off in each role, as in the standalone role ([self-metrics](self-metrics.md)).

## Load balancing

### Many ingestors behind a load balancer

The ingestors share nothing but the shared storage. Each ingestor writes only its own archive streams (`<ingestor>.<boot>`), thus you can add and remove ingestors at any time. Put any OTLP load balancer in front of them, for example the [`loadbalancing` exporter](https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/exporter/loadbalancingexporter) of the Collector:

- Use the `dns` resolver with the headless Service of the chart (`ingestor.headlessService: true`), or the `k8s` resolver.
- Use `routing_key: traceID` to send all spans of a trace to one ingestor. The ingestor does not need this: it keeps no state for each trace. Use it when the backend behind the ingestors needs complete traces, for example for tail sampling.
- Enable `retry_on_failure` and `sending_queue`. An ingestor answers with a retryable error (gRPC `UNAVAILABLE`, HTTP 503) when the shared storage fails or is too slow. The retries then go again through the load balancer, which also skips an ingestor that stopped.

[collector-loadbalancing.yaml](../examples/distributed/collector-loadbalancing.yaml) is a Collector config, and [values.yaml](../examples/distributed/values.yaml) has the chart values of a distributed release with three ingestors.

Each ingestor needs its own instance id. Do not give one `instance_id` or one data volume to more than one ingestor. Without these, each pod makes a new instance id at start.

The trace affinity stops at the ingestor. In the archive, the events of one trace can be in different partitions and different streams ([ordering](ingest.md#ordering)).

### How many instances

| Limit | Value |
|---|---|
| Analyzers that work | At most one for each partition: 8 with the default `shared_storage.partitions`, 1024 with the largest value. An analyzer without a partition waits as a spare. |
| Partitions | 1 to 1024. The first process writes the count into the storage. A process with another count does not start. To change the count, use a new `prefix`, `tenant_id` or bucket. |
| Ingestors | No fixed limit. |
| Process starts in 24 hours | 10,000 for all roles together. Main and the analyzers read at most this many status snapshots, and Main removes the ones that are offline for 24 hours. Over the limit, the Cluster page shows an error. |

Before you start a big setup, set `partitions` to the largest number of analyzers that you plan, or to a small multiple of it. Do not set it much higher: each analyzer looks for new segments in each stream of its partitions, and an ingestor has one stream in each partition.

The work of Main for one refresh (each 10 seconds) is about two small reads for each instance and four for each partition. It does not grow with the partitions times the ingestors (`TestMainReadsGrowWithInstancesOnly`). In a test on one computer with 4 CPU cores, 100 ingestors, 30 analyzers, 64 partitions and a small load, Main used 4% of one core. This test does not show a limit: the items that Main keeps in memory for the captures ([limits](storage.md)) usually need more of Main than the count of instances does.

When `otel_swissknife_analyzer_lag_seconds` grows, add analyzers up to the partition count, or set a higher `analyzer.read_parallelism` ([analyzer](analyzer.md)).

### Load-balanced destinations of an ingestor

An ingestor forwards like the standalone app, also with a [`load_balance` destination](forwarding.md#load-balancing) (static `endpoints` or `dns`, routing by `trace_id`, `service` or `round_robin`). The archive keeps each request as the ingestor received it, before the split. The client gets an answer only after the archive commit.

## Tests of the distributed setup

`internal/e2e/cluster_multi_test.go` runs real ingestors and analyzers on one shared storage, in CI (also with `-race`):

| Test | What it shows |
|---|---|
| `TestManyIngestorsManyAnalyzers` | 3 ingestors and 2 analyzers share 4 partitions. Each event is checkpointed once, and Main shows each span once. |
| `TestAnalyzerSplitTakeOver` | An analyzer loses the storage (it cannot renew or release its leases). The other analyzer takes the partitions when the leases expire. No event is lost. |
| `TestSlowSharedStorage` | Each storage call waits 30 ms. The ingestors accept, the analyzers keep up, nothing is lost. |
| `TestFlakyStorageNeverLosesAccepted` | One manifest write in five fails (the writer retries), then all fail for a short time (the clients get errors). Each accepted request is in Main. |
| `TestDistributedLoad` | 600 requests from 12 clients through 2 ingestors and 2 analyzers. It logs the rates (`go test -run DistributedLoad -v`). |
| `TestCaptureCatalogSync` | Main publishes a capture, the analyzer applies it and saves the items, Main shows them, and a delete reaches the analyzer. |

`internal/parity/multi_test.go` starts Main, two ingestors and up to three analyzers as real processes on S3 storage with faults (`go test -run Fleet ./internal/parity`). After each test, each accepted span is on Main one time, with the answer of the destination, the findings are exact, and no event waits:

| Test | What it shows |
|---|---|
| `TestFleetAnalyzerFaults` | One analyzer is killed and one hangs during the load, with compaction each second and reads of the full capture. The other analyzers take the partitions 7 to 12 seconds later, with a lease of 4 seconds. |
| `TestFleetIngestorRestart` | An ingestor is killed and starts again during the load. The clients go on through the other one. |
| `TestFleetBadStorage` | The storage is slow, then slow with errors while an analyzer is killed, then away. The clients get retryable errors, the memory stays limited, and all recovers. |
| `TestFleetUnevenPartitions` | 20,000 events of Kafka go to one partition. The events of the other partitions do not wait for them. |
| `TestFleetConcurrentSettings` | Many users change the settings on two Mains, and the leader is killed. Each version has one winner and one audit record. |

`web/src/pages/clusterPerf.test.tsx` renders the Cluster page with 500 boots and 1024 partitions, and fails when the render becomes slow.

## Examples

[examples/distributed](../examples/distributed/ingestor.yaml) has a configuration for each distributed role: [main.yaml](../examples/distributed/main.yaml), [ingestor.yaml](../examples/distributed/ingestor.yaml) and [analyzer.yaml](../examples/distributed/analyzer.yaml).

## Kubernetes

The Helm chart has two modes. `mode: standalone` (the default) runs one pod with the complete app. `mode: distributed` deploys all three roles in one release: a Deployment, a Service and a ConfigMap for each role (`<release>-otel-swissknife-main`, `-ingestor`, `-analyzer`).

- `sharedStorage` is the `shared_storage` section of all roles.
- `main`, `ingestor` and `analyzer` set the values of one role: `config` (merges into the top-level `config`), `envFrom`, `resources` and other pod settings. Give each role its own S3 access key and Secret (least privilege).
- `main.replicas`, `ingestor.replicas` and `analyzer.replicas` set the pod counts. With more than one Main, the pods [elect a leader](high-availability.md#kubernetes).
- `main.enabled`, `ingestor.enabled` and `analyzer.enabled` leave a role out, for one release for each role or cluster.
- `ingestor.kind: DaemonSet` runs one ingestor on each node.
- `serviceAccount` in a role gives it its own cloud identity, for S3 without static keys.
- Only Main has `ingress`, `httpRoute`, `mcp` and `opamp`. Only the ingestors have `arrow` and `jaeger`.

[examples/distributed/values.yaml](../examples/distributed/values.yaml) has the values of a complete setup, [values-aws.yaml](../examples/distributed/values-aws.yaml) the values for IAM roles on AWS, and [values-daemonset.yaml](../examples/distributed/values-daemonset.yaml) the values of a release with only ingestors. See the [chart README](../charts/otel-swissknife/README.md#deployment-flavors).
