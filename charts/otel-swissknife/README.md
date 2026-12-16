# otel-swissknife Helm chart

This chart deploys [otel-swissknife](https://github.com/eenchev/otel-swissknife). otel-swissknife is an OTLP proxy with a web UI. Set your exporters to send to the proxy. The proxy forwards all data to your real destinations and shows the data that goes through it.

## Install

```sh
helm install otel-swissknife oci://ghcr.io/eenchev/charts/otel-swissknife \
  --namespace observability --create-namespace \
  --set-json 'config={"destinations":[{"name":"backend","endpoint":"otel-collector.observability:4317"}]}'
```

Set the exporters to send to `otel-swissknife.observability:4317` (gRPC) or `:4318` (HTTP). Then open the UI:

```sh
kubectl -n observability port-forward svc/otel-swissknife 8080:8080
```

## Values

| Value | Default | Description |
|---|---|---|
| `config` | `{}` | The YAML configuration of the application. The chart writes it to a ConfigMap and gives it with `--config`. |
| `existingConfigMap` | `""` | Your own ConfigMap with `config.yaml`, to use in place of `config`. |
| `extraArgs` | `[]` | More flags. |
| `extraEnv`, `envFrom` | `[]` | Environment variables, for example destination credentials from a Secret. The configuration reads them as `${env:VAR}`. |
| `image.repository` | `ghcr.io/eenchev/otel-swissknife` | |
| `image.tag` | chart `appVersion` | |
| `image.digest` | `""` | Sets an exact image. It has priority over `tag`. |
| `ports.*` | `4317`, `4318`, `8080` | Container listen ports for OTLP gRPC, OTLP HTTP and the UI. |
| `service.*` | `ClusterIP`, same ports | |
| `ingress.*` | disabled | Makes the UI available. Put authentication in front of it, because captures can contain sensitive data. |
| `serviceMonitor.enabled` | `false` | Prometheus Operator scrape of `/metrics` on the UI port. |
| `replicaCount` | `1` | Captures are in memory. Thus, with more replicas, each replica shows only a part of the flow. |
| `resources` | 100m / 128Mi request, 512Mi limit | Increase the memory when you increase the capture limits. |
| `startupProbe` | `GET /livez` on `ui`, up to 60 s | Stops the liveness probe while the process starts. |
| `livenessProbe` | `GET /livez` on `ui` | The process is up and operates. |
| `readinessProbe` | `GET /readyz` on `ui` | The configuration is loaded and all enabled OTLP receivers listen. The answer is 503 during shutdown. |
| `persistence.enabled` | `false` | Keeps captures after restarts in a PersistentVolumeClaim (`--data-dir`). |

The pod runs as UID 65532 with a read-only root file system and with no capabilities. For all values, see [`values.yaml`](values.yaml).
