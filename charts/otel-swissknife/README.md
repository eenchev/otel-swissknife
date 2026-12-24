# OTEL SwissKnife Helm chart

This chart deploys [OTEL SwissKnife](https://github.com/eenchev/otel-swissknife). OTEL SwissKnife is an OTLP proxy with a web UI. Set your exporters to send to the proxy. The proxy forwards all data to your real destinations and shows the data that goes through it.

See the UI with synthetic data in the live demos: [standalone](https://standalone.otel-swissknife.interesting.services) and [distributed](https://distributed.otel-swissknife.interesting.services).

## Deployment flavors

Each flavor has an example that you can use as your values:

| Flavor | Example | Use it for |
|---|---|---|
| One pod, data in memory | the default values | A short troubleshooting session |
| One pod, files on a volume | [values.yaml](../../examples/kubernetes/values.yaml) | Captures that stay after a restart |
| One pod, SQLite on a volume | [sqlite.yaml](../../examples/kubernetes/sqlite.yaml) | The same, with SQL queries on the items |
| One pod, S3 | [s3.yaml](../../examples/kubernetes/s3.yaml) | Captures that stay, without a volume |
| Distributed, all roles in one release | [values.yaml](../../examples/distributed/values.yaml) | More traffic, on S3 or an S3-compatible store with static keys |
| Distributed, with a highly available Main | [values-ha.yaml](../../examples/distributed/values-ha.yaml) | A UI and an API that stay when a pod or a node stops |
| Distributed, with Kafka as the durable log | [values-kafka.yaml](../../examples/distributed/values-kafka.yaml) | Millions of items each second, or faster answers ([Kafka log](../../docs/kafka-log.md)) |
| Distributed on AWS, without static keys | [values-aws.yaml](../../examples/distributed/values-aws.yaml) | One IAM role for each distributed role |
| Distributed, one release for each role or cluster | [values-daemonset.yaml](../../examples/distributed/values-daemonset.yaml) | Ingestors in the clusters that send, Main in another cluster |
| An ingestor on each node | [values-daemonset.yaml](../../examples/distributed/values-daemonset.yaml) | Applications that send to their own node |
| Sidecar | [sidecar.yaml](../../examples/kubernetes/sidecar.yaml) (a manifest: the chart cannot change your pods) | The telemetry of one application |
| Behind an Ingress, with sign-in, TLS and MCP | [ingress.yaml](../../examples/kubernetes/ingress.yaml) | Access from outside the cluster |
| Behind a Gateway (Gateway API) | [gateway.yaml](../../examples/kubernetes/gateway.yaml) | Access from outside the cluster |

You can combine them. For example, `ingress`, `httpRoute` and `mcp` also work with Main in the distributed mode.

- **Separate releases**: `main.enabled`, `ingestor.enabled` and `analyzer.enabled` leave a role out of a release. Give all releases of one setup the same `sharedStorage` bucket, `prefix`, `partitions` and `encryption.key`, and the same `config.kafka_log`.
- **Cloud identity**: a role with a `serviceAccount` gets its own ServiceAccount, `<release>-otel-swissknife-<role>`. Without it, all roles use the ServiceAccount of the release. Leave out `access_key` in the S3 settings to use the identity of the pod (IRSA or EKS Pod Identity on AWS).
- **Senders outside the cluster**: set `service.type: LoadBalancer` (for the ingestors, `ingestor.service.type`), and turn on [receiver authentication](#receiver-authentication). Use `service.extraSpec` for the other Service fields, for example `loadBalancerSourceRanges`.
- **OpenShift**: the cluster selects the user id. Set `podSecurityContext.runAsUser`, `runAsGroup` and `fsGroup` to `null`.
- **Shared folder**: for development, `sharedStorage` with `type: file` works with a volume that all pods mount (`extraVolumes`, `extraVolumeMounts`). Use S3 for all other setups.

## Replicas

The `standalone` role always runs one replica, and you cannot change this. Each replica would have its own captures, stats and UI, and the replicas would not share data. If you set `replicaCount`, the chart stops with an error.

`mode: distributed` deploys the distributed [roles](../../docs/roles.md) in one release: Main (one pod by default), the ingestors and the analyzers. Each role has its own Deployment, Service and ConfigMap, named `<release>-otel-swissknife-<role>`, and the label `app.kubernetes.io/component: <role>`.

- `sharedStorage` is the `shared_storage` section of all roles. The chart stops with an error when it is empty.
- `main`, `ingestor` and `analyzer` hold the values of one role: `config` merges into the top-level `config`; `existingConfigMap`, `resources`, `env`, `extraEnv`, `envFrom`, `extraArgs`, `persistence`, `service`, the probes, `serviceAccount` and the pod settings replace the top-level values.
- `main.replicas` runs more than one Main. The pods elect a leader, and the Service of Main sends only to it. The chart adds a Role to patch pods, for the label of the leader, and the headless Service `<release>-otel-swissknife-main-replicas` ([high availability](../../docs/high-availability.md#kubernetes)).
- `ingestor.replicas` and `analyzer.replicas` set the pod counts. Put a load balancer in front of the ingestors ([load balancing](../../docs/roles.md#load-balancing)). `ingestor.headlessService: true` adds the Service `<release>-otel-swissknife-ingestor-headless` for the `dns` resolver of the Collector `loadbalancing` exporter.
- `ingestor.kind: DaemonSet` runs one ingestor on each node. `ingestor.replicas` has no effect then.
- With more than one replica or a DaemonSet, the chart refuses `persistence.enabled` and `config.instance_id`: each pod must have its own instance id.
- The ingestors and the analyzers have no UI port: the chart opens `ports.metrics` (9464) for `/metrics`, `/livez` and `/readyz`, and the probes and the ServiceMonitor use it.
- Only Main has `ingress`, `httpRoute`, `mcp` and `opamp`. Only the ingestors have `arrow` and `jaeger`.

```bash
helm install osk charts/otel-swissknife -f examples/distributed/values.yaml
```

Do not put OTEL SwissKnife in the production path of your telemetry for a long time. Put it in the flow while you troubleshoot, then remove it.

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
| `mode` | `standalone` | `standalone` (one pod) or `distributed` (Main, ingestors and analyzers). See [Replicas](#replicas). |
| `sharedStorage` | `{}` | The `shared_storage` section of all distributed roles. |
| `main`, `ingestor`, `analyzer` | | The values of each distributed role: `config`, Secrets, pod settings, `enabled`, `serviceAccount`, `replicas`, `ingestor.kind` and `ingestor.headlessService`. |
| `mcp.*` | off | The MCP server sidecar. See [MCP server sidecar](#mcp-server-sidecar). |
| `opamp.enabled` | `false` | Starts the OpAMP server ([docs/opamp.md](../../docs/opamp.md)) on `ports.opamp` (4320) and adds the `opamp` Service port (`service.opampPort`, 4320). Collectors connect to `ws://<release>-otel-swissknife.<namespace>:4320/v1/opamp`. Put agent tokens and TLS in `config.opamp`. It needs image 0.0.3 or newer. |
| `config.opamp.client` | unset | The opt-in OpAMP client: an OpAMP server sends a part of the config ([docs/opamp-client.md](../../docs/opamp-client.md)). In a distributed setup, set `main.config.opamp.client`. Put the token in a Secret and use `${env:NAME}` in `headers`. The pod needs egress to the server. |
| `config` | `{}` | The YAML configuration of the application. The chart writes it to a ConfigMap and gives it with `--config`. |
| `existingConfigMap` | `""` | Your own ConfigMap with `config.yaml`, to use in place of `config`. With `main.replicas` > 1, it must have the [leader election](../../docs/high-availability.md#kubernetes). |
| `extraArgs` | `[]` | More flags. |
| `env` | `{}` | Plain environment variables, as a map of name to value. Do not put secrets here. |
| `extraEnv` | `[]` | Environment variables as Kubernetes `EnvVar` items, for example one key of a Secret with `valueFrom.secretKeyRef`. The configuration reads them as `${env:VAR}`. |
| `envFrom` | `[]` | All keys of a Secret (`secretRef`) or a ConfigMap (`configMapRef`) as environment variables. |
| `mountFiles` | `[]` | Files from a Secret or a ConfigMap that exists, mounted read-only at `mountPath`. `subPath` mounts one key as one file. |
| `inlineFiles.files` | `{}` | Files with their contents in the values (file name to contents). The chart writes them to a Secret and mounts them. |
| `inlineFiles.mountPath` | `/secrets/files` | The directory of the inline files. |
| `extraVolumes`, `extraVolumeMounts` | `[]` | More volumes and their mounts, as Kubernetes objects, for other volume types. |
| `initContainers` | `[]` | Init containers, as Kubernetes objects. |
| `image.repository` | `ghcr.io/eenchev/otel-swissknife` | |
| `image.tag` | chart `appVersion` | Empty: the release that this chart version was tested with, never `latest`. Set it to run another release. |
| `image.digest` | `""` | Sets an exact image. It has priority over `tag`. |
| `ports.*` | `4317`, `4318`, `4319`, `8080`, `4320`, `6831`, `6832` | Container listen ports for OTLP gRPC, OTLP HTTP, OTel Arrow, the UI, OpAMP and the two Jaeger agent UDP receivers. |
| `arrow.enabled` | `false` | Opens the [OTel Arrow](../../docs/arrow.md) receiver on `ports.arrow` and `service.arrowPort` (`4319`). |
| `jaeger.enabled` | `false` | Opens the Jaeger agent UDP receivers ([protocol bridges](../../docs/protocol-bridges.md)) on `ports.jaegerCompact` (6831) and `ports.jaegerBinary` (6832), with the UDP Service ports `service.jaegerCompactPort` and `service.jaegerBinaryPort`. The chart writes the listen addresses into `config.receivers`. With `existingConfigMap`, set them in your ConfigMap. |
| `arrow.maxStreams` | `32` | The limit of open Arrow streams (`-1`: no limit). Each stream can use up to 70 MiB of memory. |
| `service.*` | `ClusterIP`, same ports | `service.extraSpec` adds more fields to the Service spec. |
| `ingress.*` | disabled | Makes the UI available. Put authentication in front of it, because captures can contain sensitive data. Also set `config.ui.allowed_hosts` to the Ingress host names, against DNS rebinding (see [DNS rebinding](../../docs/security.md#dns-rebinding)). A path can set `port` to `mcp` or `opamp` (default `ui`). |
| `httpRoute.*` | disabled | The same with the Gateway API: `parentRefs` (the Gateway), `hostnames` and `paths` (`path`, `port`). |
| `serviceMonitor.enabled` | `false` | Prometheus Operator scrape of `/metrics` on the UI port, and on the metrics port of the ingestors and analyzers. |
| `serviceMonitor.authorization`, `.basicAuth` | `{}` | The credentials of the scraper, when `config.telemetry.metrics.prometheus.auth` protects the metrics (see [Metrics](#metrics)). |
| `resources` | 100m / 128Mi request, 512Mi limit | Increase the memory when you increase the capture limits. |
| `startupProbe` | `GET /livez` on `ui`, up to 60 s | Stops the liveness probe while the process starts. |
| `livenessProbe` | `GET /livez` on `ui` | The process is up and operates. |
| `readinessProbe` | `GET /readyz` on `ui` | The configuration is loaded and all enabled OTLP receivers listen. The answer is 503 during shutdown. |
| `persistence.enabled` | `false` | Keeps captures and the stats history after restarts in a PersistentVolumeClaim (`--data-dir`). |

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

## Receiver authentication

By default, every pod that can reach the Service can send OTLP data. To require a bearer token, TLS or mTLS on the OTLP receivers, put them in `config.receivers` ([docs/receiver-auth.md](../../docs/receiver-auth.md)). Keep the token in a Secret, and the certificates in a mounted Secret. The chart sets only the listen addresses, so these settings stay.

```yaml
config:
  receivers:
    grpc:
      tokens: ["${env:OTLP_TOKEN}"]
      tls: { cert_file: /secrets/otlp-tls/tls.crt, key_file: /secrets/otlp-tls/tls.key }
    http:
      tokens: ["${env:OTLP_TOKEN}"]
      tls: { cert_file: /secrets/otlp-tls/tls.crt, key_file: /secrets/otlp-tls/tls.key }
      cors: { allowed_origins: ["https://app.example.com"] }
extraEnv:
  - name: OTLP_TOKEN
    valueFrom:
      secretKeyRef: { name: otlp-token, key: token }
mountFiles:
  - { name: otlp-tls, secret: otlp-tls, mountPath: /secrets/otlp-tls }
```

The exporters then send `Authorization: Bearer <token>`. The probes use the UI port, thus they do not change. You can change CORS later in the UI. The tokens and TLS come only from the config.

## Other features in Kubernetes

Most features need only keys in `config`. Some features also need files or ports:

- **Zipkin, Jaeger and Prometheus remote write**: These use the OTLP ports. Send Zipkin, Jaeger Thrift HTTP and remote write to port 4318, and Jaeger gRPC to port 4317. For the Jaeger agent UDP ports, set `jaeger.enabled: true`. UDP has no authentication: limit the senders with a NetworkPolicy.
- **Kafka**: Set `config.receivers.kafka` or a destination of type `kafka` ([docs/kafka.md](../../docs/kafka.md)). No port is necessary.
- **Capture storage**: `persistence.enabled` keeps the `file` store (captures and [stats history](../../docs/stats-history.md)) on a volume. For the `s3` store, no volume is necessary. Put the S3 keys and the `encryption.key` in a Secret, and read them with `extraEnv` and `${env:...}` ([docs/storage.md](../../docs/storage.md)).
- **Contract registries**: Mount the Weaver registry directories with `mountFiles` or `extraVolumes`, and give the paths in `config.contracts.registries` ([docs/contracts.md](../../docs/contracts.md)). The proxy does not download registries.
- **Collector validate**: Put a Collector binary in a volume, and add `--otelcol-validate=<path>` to `extraArgs` ([docs/collector-lint.md](../../docs/collector-lint.md)). For example, on clusters with image volumes:

  ```yaml
  extraArgs: [--otelcol-validate=/otelcol/otelcol-contrib]
  extraVolumes:
    - name: otelcol
      image: { reference: otel/opentelemetry-collector-contrib:0.167.0 }
  extraVolumeMounts:
    - { name: otelcol, mountPath: /otelcol, readOnly: true }
  ```

  On other clusters, copy the binary into an `emptyDir` volume with an init container (`initContainers`).
- **Busy pipelines**: Above `config.ui.list_rate_limit` items per second (default 50), the item list asks for a filter and shows the largest groups. The counters still count every item. A stream of the item list is one long HTTP request: if an Ingress is in front of the UI, let it keep connections open and not buffer `text/event-stream` answers. Otherwise, the UI polls ([docs/item-feed.md](../../docs/item-feed.md)).
- **Config changes in the UI**: The ConfigMap is read-only, thus **Save** is not available. Use **Download (secrets redacted)** and put the changes in your values ([docs/configuration.md](../../docs/configuration.md)). To reload a changed ConfigMap without a restart, turn on `config.config_file.reload` and call the endpoint after the kubelet updates the file ([docs/config-reload.md](../../docs/config-reload.md)).

## Metrics

In the distributed mode, the ServiceMonitors collect the metrics of all roles. Main has the metrics of the telemetry pipeline, and the ingestors and analyzers have only the metrics of their own health ([Pipeline metrics on Main](../../docs/self-metrics.md#pipeline-metrics-on-main)).

To protect the metrics, set the token in `config` (the config of all roles) and give the same Secret to the ServiceMonitor:

```yaml
config:
  telemetry:
    metrics:
      prometheus:
        auth: { tokens: ["${file:/secrets/metrics/token}"] }
mountFiles:
  - { name: metrics-token, secret: metrics-token, mountPath: /secrets/metrics }
serviceMonitor:
  enabled: true
  authorization:
    credentials: { name: metrics-token, key: token }
```

`telemetry.metrics.prometheus.tls` in `ingestor.config` and `analyzer.config` gives their metrics port HTTPS. The chart then changes the probes, as for `ui.tls`.

## MCP server sidecar

The chart can add the MCP server ([docs/mcp.md](../../docs/mcp.md)) as a second container in the pod. AI agents (MCP clients) then connect to the `mcp` port (8090) of the Service, at the path `/mcp`. The MCP server calls the API of the proxy on `127.0.0.1`. The sidecar is off by default.

The MCP server does not start without client authentication: bearer tokens, basic auth (`mcp.basicAuth`), OAuth (`mcp.oauth`) or more than one of them. For bearer tokens, make a Secret with one bearer token (16 or more characters) in each key, and give its name:

```sh
kubectl create secret generic mcp-tokens --from-literal=token="$(openssl rand -hex 24)"
```

```yaml
mcp:
  enabled: true
  readOnly: true            # false: also the tools that change the proxy
  tools:                    # optional: only some tools
    allow: [capture, stats]
    deny: [destructive]
  tokensSecret:
    name: mcp-tokens
    keys: [token]
```

Each MCP client has the `read` or the `write` role (see [Roles of the MCP clients](../../docs/mcp-roles.md)). A client with the `read` role gets only the tools that read. Set `mcp.readOnly: false`, or no client gets the write tools:

```yaml
mcp:
  enabled: true
  readOnly: false
  tokensSecret:
    name: mcp-tokens
    keys: [token]             # the write role
    readKeys: [read-token]    # the read role
  basicAuth:
    secret: mcp-users         # one key for each password or bcrypt hash
    users:
      - { username: ann, role: read, passwordKey: ann }
      - { username: bob, role: write, passwordHashKey: bob-hash }
```

The chart writes the MCP config to the ConfigMap `<release>-otel-swissknife-mcp`. The config contains only `${file:...}` references to the mounted Secrets, not the secrets. To add or replace keys of the config, use `mcp.extraConfig`. `mcp.noAuth: true` turns off the client authentication. Use it only with a NetworkPolicy.

| Value | Default | Description |
|---|---|---|
| `mcp.enabled` | `false` | Adds the MCP server container and the `mcp` Service port. |
| `mcp.image.*` | `ghcr.io/eenchev/otel-swissknife-mcp`, chart `appVersion` | |
| `mcp.readOnly` | `true` | Only the tools that read, for all roles. |
| `mcp.tools.allow`, `.deny` | `[]` | Tool names or groups to keep and to remove (see [Choose the tools](../../docs/mcp.md#choose-the-tools)). Empty `allow`: all tools. |
| `mcp.tokensSecret.name`, `.keys` | `""`, `[token]` | The Secret with the bearer tokens of the MCP clients. It is mounted in `/secrets/mcp-tokens`. |
| `mcp.tokensSecret.readKeys` | `[]` | Keys of the same Secret with tokens of the `read` role. The tokens of `keys` have the `write` role. |
| `mcp.basicAuth.secret`, `.users` | off | Users with a `username`, a `role` (`read` or `write`) and the key of their password (`passwordKey`) or bcrypt hash (`passwordHashKey`) in the Secret, mounted in `/secrets/mcp-users`. |
| `mcp.allowedHosts` | `[]` | Host names that the MCP server accepts, against DNS rebinding (see [DNS rebinding](../../docs/security.md#dns-rebinding)). IP addresses are always accepted. |
| `mcp.oauth.issuer`, `.resource`, `.audience`, `.scopes` | off | OAuth 2.1 access tokens of an authorization server (see [OAuth](../../docs/mcp.md#oauth)). Set `issuer` and `resource` (the URL that the clients use). |
| `mcp.oauth.roles.claim`, `.read`, `.write` | off | The claim of the token and its values that give the `read` and the `write` role (see [OAuth roles](../../docs/mcp-roles.md#oauth-roles)). |
| `mcp.oauth.userClaim` | `""` (`sub`) | The claim with the user name for the audit. |
| `mcp.proxyAuth.username`, `.passwordSecret` | `""` | Basic auth to the proxy. The password Secret is mounted in `/secrets/mcp-proxy-auth`. |
| `mcp.proxyTLS.*` | off | TLS and mTLS to the proxy: a Secret with `ca.crt`, `tls.crt` and `tls.key`, mounted in `/secrets/mcp-proxy-tls`. |
| `mcp.tls.*` | off | HTTPS for the MCP clients: a Secret with `tls.crt` and `tls.key` (for example from cert-manager). Set `clientCAKey` for mTLS. |
| `mcp.proxyURL` | automatic | `http://127.0.0.1:<ports.ui>`, or `https://` when `ui.tls` is in `config`. |
| `mcp.metrics.*` | `/metrics`, on | The ServiceMonitor also collects the MCP metrics when `serviceMonitor.enabled` is `true`. `groups: {runtime: true}` adds the Go runtime metrics. |
| `mcp.metrics.tokensSecret.name`, `.key` | `""`, `token` | Protects the metrics path with the bearer token of this Secret. The ServiceMonitor uses the same Secret. |
| `mcp.logs.level`, `.format` | `info`, `text` | The logs of the MCP server: `debug`, `info`, `warn` or `error`, and `text` or `json`. |
| `mcp.extraConfig`, `mcp.extraArgs`, `mcp.extraEnv`, `mcp.resources` | | |

The probes of the sidecar use `GET /healthz`, with HTTPS when `mcp.tls` is on, or TCP when the MCP clients need a certificate.

### Basic auth and TLS to the proxy

The proxy and the MCP server must agree. The user of the MCP server must be a `ui.auth.basic` user in `config`. Mount its password into the proxy with `mountFiles`, from the same Secret:

```yaml
config:
  ui:
    tls:
      cert_file: /secrets/ui-tls/tls.crt
      key_file: /secrets/ui-tls/tls.key
      client_ca_file: /secrets/ui-tls/ca.crt
      client_cert: optional
    auth:
      basic:
        users:
          - { username: mcp, password: "${file:/secrets/mcp-proxy/password}" }
mountFiles:
  - { name: ui-tls, secret: ui-tls, mountPath: /secrets/ui-tls }
  - { name: mcp-proxy, secret: mcp-proxy, mountPath: /secrets/mcp-proxy }
mcp:
  enabled: true
  tokensSecret: { name: mcp-tokens }
  proxyAuth: { username: mcp, passwordSecret: { name: mcp-proxy, key: password } }
  proxyTLS: { secret: mcp-client-tls }
```

## TLS on the UI port

When `config` has `ui.tls` with `cert_file`, the chart changes the UI probes to HTTPS. When `ui.tls` has `client_ca_file` and `client_cert` is `require` (the default), the chart uses TCP probes, because a Kubernetes HTTP probe does not send a client certificate. Set `serviceMonitor.tlsConfig` for the scraper. With `existingConfigMap`, the chart cannot read `ui.tls`: set the probes and `mcp.proxyURL` yourself.

## Verify the chart signature

Each chart release is signed with keyless cosign by digest. To verify a release, use:

```sh
cosign verify ghcr.io/eenchev/charts/otel-swissknife:0.5.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/eenchev/otel-swissknife/\.github/workflows/release-chart\.yml@refs/tags/chart/otel-swissknife-'
```
