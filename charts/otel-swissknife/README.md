# otel-swissknife Helm chart

This chart deploys [otel-swissknife](https://github.com/eenchev/otel-swissknife). otel-swissknife is an OTLP proxy with a web UI. Set your exporters to send to the proxy. The proxy forwards all data to your real destinations and shows the data that goes through it.

## One replica only

otel-swissknife is a tool for tests and troubleshooting. It is not a distributed production component. The chart always runs one replica, and you cannot change this. Each replica has its own captures, stats and UI, and the replicas do not share data. If you set `replicaCount`, the chart stops with an error.

Do not put otel-swissknife in the production path of your telemetry for a long time. Put it in the flow while you troubleshoot, then remove it.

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
| `env` | `{}` | Plain environment variables, as a map of name to value. Do not put secrets here. |
| `extraEnv` | `[]` | Environment variables as Kubernetes `EnvVar` items, for example one key of a Secret with `valueFrom.secretKeyRef`. The configuration reads them as `${env:VAR}`. |
| `envFrom` | `[]` | All keys of a Secret (`secretRef`) or a ConfigMap (`configMapRef`) as environment variables. |
| `mountFiles` | `[]` | Files from a Secret or a ConfigMap that exists, mounted read-only at `mountPath`. `subPath` mounts one key as one file. |
| `inlineFiles.files` | `{}` | Files with their contents in the values (file name to contents). The chart writes them to a Secret and mounts them. |
| `inlineFiles.mountPath` | `/secrets/files` | The directory of the inline files. |
| `extraVolumes`, `extraVolumeMounts` | `[]` | More volumes and their mounts, as Kubernetes objects, for other volume types. |
| `image.repository` | `ghcr.io/eenchev/otel-swissknife` | |
| `image.tag` | chart `appVersion` | |
| `image.digest` | `""` | Sets an exact image. It has priority over `tag`. |
| `ports.*` | `4317`, `4318`, `8080` | Container listen ports for OTLP gRPC, OTLP HTTP and the UI. |
| `service.*` | `ClusterIP`, same ports | |
| `ingress.*` | disabled | Makes the UI available. Put authentication in front of it, because captures can contain sensitive data. |
| `serviceMonitor.enabled` | `false` | Prometheus Operator scrape of `/metrics` on the UI port. |
| `resources` | 100m / 128Mi request, 512Mi limit | Increase the memory when you increase the capture limits. |
| `startupProbe` | `GET /livez` on `ui`, up to 60 s | Stops the liveness probe while the process starts. |
| `livenessProbe` | `GET /livez` on `ui` | The process is up and operates. |
| `readinessProbe` | `GET /readyz` on `ui` | The configuration is loaded and all enabled OTLP receivers listen. The answer is 503 during shutdown. |
| `persistence.enabled` | `false` | Keeps captures after restarts in a PersistentVolumeClaim (`--data-dir`). |

The pod runs as UID 65532 with a read-only root file system and with no capabilities. For all values, see [`values.yaml`](values.yaml).

[`values.schema.json`](values.schema.json) gives the names and types of all values. Helm checks your values against it before it renders the chart. An unknown value, for example a typing error or `replicaCount`, or a wrong type stops the install with an error.

## Credentials from Secrets

Do not write credentials in `config`. The chart writes `config` to a ConfigMap, and everyone who can read ConfigMaps can read it. Keep credentials in a Secret, and give them to the pod as environment variables or as files.

Environment variables: The configuration reads `${env:VAR}`.

```yaml
config:
  destinations:
    - name: vendor
      endpoint: https://otlp.vendor.example.com/otlp
      protocol: http/protobuf
      headers:
        api-key: ${env:VENDOR_API_KEY}
extraEnv:
  - name: VENDOR_API_KEY
    valueFrom:
      secretKeyRef: { name: vendor-otlp, key: api-key }
envFrom:
  - secretRef: { name: more-credentials }   # all keys of the Secret
```

Files: Use `mountFiles` for a Secret or a ConfigMap that exists. Give the file paths in the configuration, for example the TLS files of a destination.

```yaml
config:
  destinations:
    - name: secure
      endpoint: collector.secure:4317
      tls: { ca_file: /secrets/ca.crt, cert_file: /secrets/secure-tls/tls.crt, key_file: /secrets/secure-tls/tls.key }
mountFiles:
  - name: secure-tls              # a directory with one file for each key
    secret: secure-collector-tls
    mountPath: /secrets/secure-tls
  - name: ca                      # one key as one file
    configMap: ca-bundle
    subPath: ca.crt
    mountPath: /secrets/ca.crt
```

Inline files: Use `inlineFiles` to give the contents in the values. The chart writes them to the Secret `<release>-otel-swissknife-files` and mounts them in `/secrets/files`. When a file changes, the pod restarts. To read a file from your computer, use `--set-file`:

```sh
helm upgrade --install otel-swissknife oci://ghcr.io/eenchev/charts/otel-swissknife \
  --set-file inlineFiles.files.token=./token.txt
```

The file is then `/secrets/files/token`. To use the content of a file as a value, write `${file:<path>}`:

```yaml
config:
  destinations:
    - name: vendor
      endpoint: https://otlp.vendor.example.com/otlp
      headers:
        authorization: Bearer ${file:/secrets/files/token}
```

All files are read-only. Do not mount files below `/etc/otel-swissknife`, because the configuration is there. For other volume types, use `extraVolumes` and `extraVolumeMounts`.

## Verify the chart signature

Each chart release is signed with keyless cosign by digest. To verify a release, use:

```sh
cosign verify ghcr.io/eenchev/charts/otel-swissknife:0.0.1 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/eenchev/otel-swissknife/\.github/workflows/release-chart\.yml@refs/tags/chart/otel-swissknife-'
```
