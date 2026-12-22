# Deployment and self-observability

## Deployment

- **Laptop**: Use `go install` or a release binary. Run `otel-swissknife --forward grpc://localhost:14317`. Set the application to send to port 4317.
- **Docker**: The image is small and static (distroless) and does not run as root. It is multi-architecture (amd64 and arm64). Ports: 4317, 4318 and 8080. Use a volume for `storage.data_dir`. See [examples/docker-compose](../examples/docker-compose).
- **Kubernetes sidecar**: Add the container to the pod. Set `OTEL_EXPORTER_OTLP_ENDPOINT` of the application to `localhost:4317`. Set the proxy to forward to the real Collector. Use low resource requests (for example 50m CPU and 64 MiB). To open the UI, use `kubectl port-forward`. See [sidecar.yaml](../examples/kubernetes/sidecar.yaml).
- **Kubernetes Deployment**: Use the Helm chart in `charts/otel-swissknife`. It puts a Service in front of ports 4317 and 4318, and it supplies the configuration with a ConfigMap and the secrets with environment variables. By default, the chart deploys one pod, because each standalone process has its own captures and stats. For more traffic, use the distributed [roles](roles.md#kubernetes). The chart README lists all [deployment flavors](../charts/otel-swissknife/README.md#deployment-flavors) with an example for each one. Remove the Deployment when the troubleshooting is complete.
- **Health endpoints** on the UI port: `/livez` answers 200 while the process operates. `/readyz` answers 200 when the configuration is loaded and all enabled OTLP receivers listen. In other conditions, and during shutdown, it answers 503 with a JSON reason. `/leaderz` answers 200 on a process that serves the UI, and 503 on a [standby Main](high-availability.md#load-balancer). A graceful shutdown completes the requests in progress and empties the forward queues in a time limit.
- **Memory**: All buffers have limits: the live tail (`capture.tail_size`), the item count of each capture (`limits.max_items`), the request records (`capture.request_log_size`) and the queue of each destination (`queue.size`). When a buffer is full, the proxy drops and counts data. It does not block the clients.
- **Memory limit of the container**: At the start, the proxy reads the memory limit of its cgroup and sets the Go memory limit to 90% of it. Near the limit, the garbage collector runs more often, thus garbage does not stop the container (`OOMKilled`). To use another value, set the `GOMEMLIMIT` environment variable, for example `GOMEMLIMIT=400MiB`. `GOMEMLIMIT=off` sets no limit.

## Self-observability

The proxy gives data about itself. This data is separate from the traffic that it debugs.

```yaml
telemetry:
  logs:
    level: info                 # debug | info | warn | error
    format: text                # text | json
    otlp:                       # optional: also send the logs over OTLP
      endpoint: collector:4317
      protocol: grpc
    otlp_disabled: false        # true: stop the OTLP export of the logs
  metrics:
    prometheus:
      disabled: false
      path: /metrics            # on the UI listener
      # auth, tls: see Self-metrics, "Authentication of the metrics path"
    otlp:                       # optional: also push the metrics over OTLP
      endpoint: collector:4317
      protocol: grpc
    interval: 30s               # 1s to 1h
    otlp_disabled: false        # true: stop the OTLP push of the metrics
```

### Change the settings while the proxy runs

Open **Health** > **Logs and metrics** → **Own logs and OTLP export** (on Main: **Cluster** > **Logs and metrics**). You can change these settings. They apply at once:

- The log level.
- The console format: text or JSON.
- The OTLP export of the logs: on or off.
- The OTLP push of the metrics: on or off, and the interval.

The export targets (endpoint, protocol, headers and TLS) come from the config file only. The UI and the API show the endpoint, but they cannot change a target or add one. Without a target in the config, the export stays off. The Prometheus path also comes from the config file or the flag only.

The API is `GET` and `PUT /api/v1/self-telemetry`. The MCP tools are `get_self_telemetry` and `set_self_telemetry`. **Save to config file** writes the changes. **Reload from file** applies the settings of the file again. In a distributed setup, Main can change these settings of [each process](cluster.md#own-logs-and-metrics-of-each-process).

Logs:

- The proxy writes structured logs with `log/slog`, in text or JSON, always to the console (stderr). Optionally, it also sends them as OTLP logs.
- The configuration or a flag (`--log-level`, `--log-format`) sets the level and the format. The UI can change the level and the format while the proxy runs.
- The proxy logs these events: start and stop, changes to listeners and destinations, backend errors, drops and configuration reloads. It never logs telemetry payloads or secret header values.
- With the level `debug`, the proxy also logs each API request, each periodic task and each command. The level `warn` has the failures of the periodic tasks (`task failed`).
- In the distributed roles, each line has `process_role` and `process_instance`. The OTLP logs and metrics have `service.instance.id` and `otel_swissknife.role` as resource attributes.
- When the OTLP export of the own logs fails, the error is on the console in the same format. An error that stops the start is JSON too when the format is JSON.

Metrics:

- The Prometheus endpoint is on the UI listener, at `telemetry.metrics.prometheus.path` (or the flag `--metrics-path`). With `telemetry.metrics.prometheus.listen` (or `--metrics-listen`), it is on a separate listener with `/livez` and `/readyz`; the `ingestor` and `analyzer` [roles](roles.md) have only this listener. It does not need a sign-in, but you can [protect it](self-metrics.md#authentication-of-the-metrics-path) with a token, basic auth or mTLS. The optional OTLP export pushes the same metrics each `interval`.
- All metric names start with `otel_swissknife_`. They count the received requests, items and bytes by signal and transport; the forwarded requests and items, the failures, retries and drops by destination; the queue depth; the captures; and the results of the checks and detectors.
- The attributes have a limit, for example signal, transport, destination name and result. There are no client or service names.
- The metrics are in groups that you can turn on and off. See [Self-metrics](self-metrics.md).
- The Grafana dashboards in `dashboards/` show these metrics. See [Grafana dashboards](dashboards.md).

Feedback loop:

- The OTLP export of the own logs and metrics has the header `x-otel-swissknife-resend: self`. An OTEL SwissKnife that receives this header only counts the request. It does not forward or capture it. Thus you can send the own telemetry to the proxy itself, and there is no loop.

## Test traffic

The binary has a small traffic generator. Use it to try the proxy without a real application:

```sh
otel-swissknife loadgen -endpoint localhost:4317 -signals traces,metrics,logs,profiles -rate 5 -duration 1m
```

| Flag | Default | Description |
| --- | --- | --- |
| `-endpoint` | `localhost:4317` | The gRPC `host:port`, or `http://host:4318` with `-protocol http` |
| `-protocol` | `grpc` | `grpc` or `http` (OTLP/HTTP protobuf) |
| `-signals` | `traces,metrics,logs` | The signals to send |
| `-rate` | `2` | Requests per second for each signal |
| `-batch` | `10` | Spans, data points or log records in each request |
| `-errors` | `10` | Percent of traces and logs that are errors |
| `-duration` | `0` | Stop after this time. `0` sends until you push Ctrl-C |

The generator links the logs and the exemplars to recent spans, thus the trace view shows linked data. To send a request that you compose, at a rate, use the load generator of the Composer ([Load generator](load-generator.md)).
