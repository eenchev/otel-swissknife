# otel-swissknife Helm chart

Deploys [otel-swissknife](https://github.com/eenchev/otel-swissknife), an OTLP
proxy with a web UI: point your exporters at it, and it forwards everything to
your real destinations while showing what passes through.

## Install

```sh
helm install otel-swissknife oci://ghcr.io/eenchev/charts/otel-swissknife \
  --namespace observability --create-namespace \
  --set-json 'config={"destinations":[{"name":"backend","endpoint":"otel-collector.observability:4317"}]}'
```

Then point exporters at `otel-swissknife.observability:4317` (gRPC) or
`:4318` (HTTP), and open the UI:

```sh
kubectl -n observability port-forward svc/otel-swissknife 8080:8080
```

## Values

| Value | Default | Description |
|---|---|---|
| `config` | `{}` | The application's YAML config, written to a ConfigMap and passed with `--config`. |
| `existingConfigMap` | `""` | A ConfigMap of yours holding `config.yaml`, instead of `config`. |
| `extraArgs` | `[]` | Extra flags. |
| `extraEnv`, `envFrom` | `[]` | Environment, e.g. destination credentials from a Secret, read in the config as `${env:VAR}`. |
| `image.repository` | `ghcr.io/eenchev/otel-swissknife` | |
| `image.tag` | chart `appVersion` | |
| `image.digest` | `""` | Pins an exact image; wins over `tag`. |
| `ports.*` | `4317`, `4318`, `8080` | Container listen ports for OTLP gRPC, OTLP HTTP and the UI. |
| `service.*` | `ClusterIP`, same ports | |
| `ingress.*` | disabled | Exposes the UI. Put authentication in front of it: captures can hold sensitive data. |
| `serviceMonitor.enabled` | `false` | Prometheus Operator scrape of `/metrics` on the UI port. |
| `replicaCount` | `1` | Captures are in memory, so more replicas each show a slice of the flow. |
| `resources` | 100m / 128Mi request, 512Mi limit | Raise the memory with the capture limits. |
| `startupProbe` | `GET /livez` on `ui`, up to 60 s | Holds off the liveness probe while the process starts. |
| `livenessProbe` | `GET /livez` on `ui` | The process is up and serving. |
| `readinessProbe` | `GET /readyz` on `ui` | Config loaded and every enabled OTLP receiver listening; 503 while shutting down. |
| `persistence.enabled` | `false` | Keeps captures across restarts in a PersistentVolumeClaim (`--data-dir`). |

The pod runs as UID 65532 with a read-only root filesystem and every
capability dropped. See [`values.yaml`](values.yaml) for every value.
