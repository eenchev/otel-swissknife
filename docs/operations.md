# Deployment and self-observability

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 7a. Deployment

- **Laptop**: Use `go install` or a release binary. Run `otel-swissknife --forward grpc://localhost:14317`. Set the application to send to port 4317.
- **Docker**: The image is small and static (distroless or scratch) and does not run as root. It is multi-architecture (amd64 and arm64). Ports: 4317, 4318 and 8080. Use a volume for `storage.dir`. *(The Dockerfile exists.)*
- **Kubernetes sidecar**: Add the container to the pod. Set `OTEL_EXPORTER_OTLP_ENDPOINT` of the application to `localhost:4317`. Set the proxy to forward to the real collector. Use low resource requests (for example 50m CPU and 64 MiB). The configuration sets the memory limits. To open the UI, use `kubectl port-forward`.
- **Kubernetes Deployment**: Put a Service in front of ports 4317 and 4318. Supply the configuration with a ConfigMap and the secrets with environment variables. Use the Helm chart. The chart always deploys exactly one replica. The proxy is a tool for tests and troubleshooting. It is not a distributed tool, thus there is no setting for more replicas. Remove the Deployment when the troubleshooting is complete.
- Health endpoints on the UI port: `/livez` (also `/healthz`) answers 200 while the process operates. `/readyz` answers 200 when the configuration is loaded and all enabled OTLP receivers listen. In other conditions, and during shutdown, it answers 503 with a JSON reason. A graceful shutdown completes the requests in progress and empties the forward queues in a time limit.
- Memory safety is most important in Kubernetes, as a sidecar or as a Deployment. Use the global limit, the limits for each capture and the request-record ring with a limit. The proxy drops and counts data. It does not block.

## 7b. Self-observability (decided)

The proxy gives data about itself. This data is separate from the traffic that it debugs.

```yaml
ui:
  listen: 127.0.0.1:8080          # configurable port/address for UI + API

self:
  logs:
    level: info                   # debug | info | warn | error; changeable at runtime from the UI
    format: json                  # json | text
    output: stdout                # console output always on (stdout or stderr)
    otlp:                         # optional, off by default
      enabled: false
      endpoint: collector:4317
      protocol: grpc              # grpc | http/protobuf
      headers: {}
  metrics:
    prometheus:
      enabled: true
      listen: ""                  # empty = serve on the UI listener; or e.g. 0.0.0.0:9464 for a separate port
      path: /metrics
    otlp:                         # optional, off by default
      enabled: false
      endpoint: collector:4317
      protocol: grpc
      interval: 30s
  resource: { service.name: otel-swissknife }   # plus host / k8s attributes from env
```

Logs
- The proxy writes structured logs with `log/slog`, in JSON or text, always to the console. Optionally, it also exports them as OTLP logs through the otelslog bridge.
- The configuration or a flag (`--log-level`) sets the level. You can change the level at runtime in the UI and the API.
- The proxy logs these events: start and stop, changes to listeners and destinations, backend errors, drops and configuration reloads. Backend errors have a rate limit: one line for each destination in each interval, with a count. Thus a stopped backend cannot fill the log. The proxy never logs telemetry payloads or secret header values.

Metrics
- The proxy records metrics one time with the OpenTelemetry Go metrics API. One or both readers export them:
  - A Prometheus endpoint. You can set the path and the port. By default it is on the UI listener. A separate listener is possible. Thus you can make the metrics available while the UI stays on localhost.
  - A periodic OTLP exporter.
- Instruments (prefix `otelsk.`): received requests, items and bytes by signal and transport; forwarded requests and items, failures, retries and drops by destination; forward latency histogram; queue depth; tap drops; capture matched, kept and dropped; memory that captures use; active captures; resend and Composer sends.
- The Grafana dashboards in `dashboards/` show these metrics. See [Grafana dashboards](dashboards.md).
- Cardinality has a limit. The attributes are signal, transport, destination name and result. There are no client or service names.

Feedback-loop guard
- If the OTLP endpoint for self-telemetry is one of the receivers of the proxy, the proxy does not start and shows a clear error. To permit this, set `self.allow_loopback: true`.
- When loopback is permitted, the proxy forwards its own telemetry. By default, it does not put this telemetry into captures, the live tail or UI stats. It finds this telemetry by `service.name=otel-swissknife` and a mark header.

The health endpoints `/healthz` and `/readyz` are on the UI listener. When a separate metrics listener is set, they are also on that listener.
