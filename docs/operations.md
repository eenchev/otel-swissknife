# Deployment and self-observability

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 7a. Deployment

- **Laptop**: `go install` or a release binary; `otel-swissknife --forward grpc://localhost:14317` and point the app at :4317.
- **Docker**: small static image (distroless/scratch, non-root), multi-arch amd64/arm64. Ports 4317, 4318, 8080. Volume for `storage.dir`. *(Dockerfile exists)*
- **Kubernetes sidecar**: add the container to the pod, point the app's `OTEL_EXPORTER_OTLP_ENDPOINT` at `localhost:4317`, forward to the real collector. Low resource requests (e.g. 50m CPU / 64 MiB), memory caps from config. UI reached via `kubectl port-forward`.
- **Kubernetes Deployment / gateway**: Service in front of 4317/4318; config via ConfigMap, secrets via env. Example manifests and a Helm chart **[guess: manifests first, Helm later]**.
  With more than one replica each pod has its own UI and data; v1 does not aggregate across replicas, so for troubleshooting run one replica or port-forward to a specific pod.
- Health on the UI port: `/livez` (also `/healthz`) answers 200 while the process serves; `/readyz` answers 200 once the config is loaded and every enabled OTLP receiver is listening, and 503 with a JSON reason otherwise or while shutting down. Graceful shutdown drains in-flight requests and forward queues within a timeout.
- Memory safety matters most in sidecar/gateway mode: global cap, per-capture caps, bounded request-record ring, drop-and-count instead of blocking.

## 7b. Self-observability (decided)

The proxy reports on itself, separately from the traffic it debugs.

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
- Structured logs via `log/slog`, JSON or text, to the console always; optionally also exported as OTLP logs through the otelslog bridge.
- Level set by config/flag (`--log-level`) and switchable at runtime from the UI and API.
- What is logged: start/stop, listener and destination changes, backend errors (rate-limited, one line per destination per interval with a count, so a dead backend cannot flood the log), drops, config reload. Never telemetry payloads or secret header values.

Metrics
- Recorded with the OpenTelemetry Go metrics API once, exported through one or both readers: a Prometheus endpoint (path and port configurable, on the UI listener by default or a separate listener so it can be exposed while the UI stays on localhost) and/or a periodic OTLP exporter.
- Instruments (prefix `otelsk.`): received requests/items/bytes by signal and transport; forwarded requests/items, failures, retries and drops by destination; forward latency histogram; queue depth; tap drops; capture matched/kept/dropped; memory used by captures; active captures; resend/composer sends.
- Cardinality is bounded: attributes are signal, transport, destination name, result; no client or service names.

Feedback-loop guard
- If the self-telemetry OTLP endpoint points at one of the proxy's own receivers, it is refused at startup with a clear error unless `self.allow_loopback: true`.
- With loopback allowed, self telemetry is forwarded but excluded from captures, live tail and UI stats by default (recognised by `service.name=otel-swissknife` plus a marker header).

Health endpoints `/healthz` and `/readyz` live on the UI listener and, when set, also on the separate metrics listener.
