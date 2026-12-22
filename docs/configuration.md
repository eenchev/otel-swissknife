# Configuration and runtime control

## Configuration file and flags

The proxy uses one YAML file (`--config`). The proxy refuses unknown keys. It expands `${env:VAR}` to the value of an environment variable and `${file:/path}` to the content of a file. Use them for credentials. See [credentials](credentials.md). [`examples/config.yaml`](../examples/config.yaml) shows all sections.

`runtime.role` sets the [role](roles.md) of the process. The default is `standalone`, with no shared storage. The distributed roles need `shared_storage`; only the `ingestor` role uses the `ingest` section ([distributed ingestion](ingest.md)), only the `analyzer` role uses the `analyzer` section ([analyzer processing](analyzer.md)), and only the `main` role uses `leader_election` ([high availability](high-availability.md)). `shared_storage.status_interval` sets the heartbeat of the [cluster status](cluster.md). `shared_storage.command_poll` (default 1s) and `shared_storage.disable_commands` control how an ingestor runs the commands of Main ([Commands from Main](cluster.md#commands-from-main)). `shared_storage.settle_time` (default 1m) is how long a change of the live analyzers or of an ingestor boot must stay before the cluster acts on it ([Many analyzers](analyzer.md#many-analyzers)). On Main, `shared_storage.settings_editors` and `shared_storage.traffic_editors` list the users that can change the desired settings of the ingestors and the analyzers; `shared_storage.disable_settings` makes an ingestor or an analyzer use only its config file ([Settings from Main](cluster.md#settings-from-main)). `shared_storage.preflight_timeout` (default 10s, at most 5m) is how long Main waits for the running ingestors or analyzers to check cluster-wide settings before it publishes them ([Preflight](cluster.md#preflight)). On Main, `shared_storage.show_gone` (default 1h, at most 24h) is how long the [diagram](cluster.md#diagram) shows a process that stopped or went away. A role change needs a restart.

The [OpAMP server](opamp.md) (`opamp`) is off by default. `--opamp-listen` sets its listen address. Set the other OpAMP settings in the file. The opt-in [OpAMP client](opamp-client.md) (`opamp.client`) takes a part of the config from an OpAMP server.

Flags set the usual settings: `--grpc-listen`, `--http-listen`, `--arrow-listen`, `--ui-listen`, `--response-mode`, `--data-dir`, `--log-level`, `--log-format`, `--metrics-path`, `--metrics-listen`, `--role`, `--opamp-listen`, and `--forward <url>`, which you can use more than one time. `--otelcol-validate PATH` and `--otelcol-validate-timeout` turn on the `otelcol validate` run of the Collector lint ([Collector config lint](collector-lint.md)). The config file has no key for it. A flag is stronger than the file. `--version` shows the version.

You can define captures in the file, or make them at runtime in the UI or the API. A capture that you make at runtime stays after a restart only when it has `persist: true` and a store is set. See [capture storage](storage.md).

## Runtime control of receivers and destinations

You can change receivers and destinations in the UI while the proxy runs. The **identity** of a receiver or a destination comes only from the configuration file: the address (listen address, endpoint, protocol, load-balancing backends, Kafka brokers) and the credentials (TLS, headers, Kafka SASL). All other settings can change in the UI. To change an identity, edit the file and reload it (SIGHUP, the reload endpoint, or **Reload** in the UI). See [config reload and endpoint lock](config-reload.md).

Receivers (gRPC, HTTP, [OTel Arrow](arrow.md), the Jaeger UDP ports and Kafka):

- Enable or disable a receiver. Change the maximum request size, CORS of the OTLP/HTTP receiver, and the topics and the consumer group of the Kafka receiver. The tokens and TLS of a receiver come only from the file (see [receiver authentication](receiver-auth.md)).
- When you disable a receiver, it stops accepting new connections. It waits up to 5 s for the requests in progress. Then it closes the listener.

Destinations:

- Destination types: OTLP (gRPC or HTTP, the default), `blackhole`, `kafka` (see [Kafka](kafka.md)) and `arrow` (see [OTel Arrow](arrow.md)).
- Enable or disable a destination (in the "⋯" menu of its row, with Test, Batches and Remove). Select the primary. Change the signals, the timeout, the queue, the retries, the compression, the batching, the forwarded headers, the load-balancing routing and the fault injection. Remove a destination. You can add only black hole destinations.
- A disabled destination gets no data. When the primary is disabled, the clients get OK.
- An edit makes a new sender and replaces the old sender. The old sender completes the sends in progress. When you remove a destination, the proxy drops its queue and counts the dropped data.
- **Test connection** checks a destination step by step. See [connection test](connection-test.md).

## Save to the file

At start, the proxy loads the configuration file. You can then edit the settings in the UI, and you can **save them back to the file**.

- UI edits apply immediately, but they are not saved at first. The Settings page (on Main: **Cluster** > **Logs and metrics**) shows the configuration as modified, with a diff against the file. It has the buttons **Save to config file** and **Reload from file**.
- Save writes the YAML atomically (a temporary file, then a rename). It keeps the previous version as `<config>.bak`. It edits the YAML node tree. Thus comments, the sequence of keys and `${env:VAR}` references do not change. The proxy never writes expanded secret values into the file. If the file has YAML aliases (`*name`) or merge keys (`<<`), Save writes a copy of the values, with their references, in place of each of them.
- **Autosave** (off by default): Use the switch in the UI or `config: { autosave: true }` in the file. Then the proxy saves each change immediately after it applies the change. When you change the autosave setting, the proxy saves immediately, thus the file keeps the setting. Autosave never writes over edits that a person made to the file on disk. If this conflict occurs, autosave stops and the UI shows the reason until you save or reload. When an autosave fails, the live change stays.
- If the file changed on disk after the proxy loaded it, Save shows the conflict. You can then write over the file or reload it.
- **Download (secrets redacted)** gives you the file as Save writes it, with the UI changes, the comments and the `${env:VAR}` references. The download replaces each secret value with `<redacted>`: header values, passwords, password hashes, client and session secrets, tokens and the S3 secret key. A `${env:VAR}` or `${file:/path}` reference is not a secret, thus it stays. Save always keeps the secrets in the file on disk. The diff on the Settings page also shows `<redacted>` in place of the secrets.
- Read-only file (for example a Kubernetes ConfigMap): Save is not available, and the UI shows the reason. **Download (secrets redacted)** gives you the edited configuration. Put the secrets back, or use `${env:VAR}` references. Apply it yourself, for example to the Helm values. Until then, the changes stay only until a restart.
- Without `--config` (only flags), Save writes a new file at the path that you give. The name must end with `.yaml` or `.yml`, and the file must not exist.

## Safety

By default, the UI listens only on localhost (`127.0.0.1:8080`), because a person with UI access can see the captured data and change the flow. To open the UI on the network, set [UI sign-in](ui-auth.md) and, if necessary, `ui.tls`. See [security](security.md).

## API

- `GET /api/v1/receivers`, `PUT /api/v1/receivers/{kind}` (the address cannot change; a body without `listen` keeps it), `POST /api/v1/receivers/{kind}/{enable|disable}`
- `GET /api/v1/destinations`, `POST /api/v1/destinations` (black hole only), `PUT` and `DELETE /api/v1/destinations/{name}` (the identity cannot change), `POST /api/v1/destinations/{name}/{enable|disable|test}`, `GET /api/v1/destinations/{name}/batches` (see [Compression and batching](batching.md))
- `GET /api/v1/arrow`, `DELETE /api/v1/arrow`: the Arrow and the OTLP sizes of the OTel Arrow receiver and destinations (see [OTel Arrow](arrow.md))
- `GET /api/v1/opamp/agents`, `GET /api/v1/opamp/agents/{id}`, `PUT /api/v1/opamp/agents/{id}/config`, `POST /api/v1/opamp/agents/{id}/restart`: the OpAMP agents, a remote config and a restart (see [OpAMP agents](opamp.md))
- `GET /api/v1/opamp/client`: the state of the [OpAMP client](opamp-client.md), and the sections that the OpAMP server manages
- `GET /api/v1/config/file/download`: the file as Save writes it, with the UI changes and with the secrets redacted
- `GET /api/v1/config/file`: the file status (path, writable or the reason why not, modified, diff against the file, autosave, last autosave error)
- `POST /api/v1/config/save`, `POST /api/v1/config/reload`
- `GET` and `PUT /api/v1/settings`: the response mode (`response_mode`) and the [service attributes](service-attributes.md) (`service_attributes`). A `PUT` changes only the fields that it has.
- `PUT /api/v1/config/autosave` (`{"enabled": true|false}`)
- `GET /api/v1/config`: the effective configuration, with secrets hidden (`?download=1` downloads it as YAML)
