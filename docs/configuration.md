# Configuration and runtime control

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 7. Configuration

The proxy uses one YAML file (`--config`). It expands `${env:VAR}` to the value of an environment variable and `${file:/path}` to the content of a file. Use them for credentials. See [Credentials](credentials.md). Flags set the usual settings (`--grpc-listen`, `--http-listen`, `--ui-listen`, and `--forward <url>`, which you can use more than one time). You can define captures in the configuration or make them at runtime in the UI or the API. Captures that you make at runtime stay after a restart only when persistence is on. Receivers and destinations come from this file. You can then change their settings (but not their addresses or credentials) in the UI and save them back to the file (6a). To change an address, edit the file and reload it (SIGHUP, the reload endpoint, or Reload in the UI).

## 6a. Runtime control of receivers and destinations (decided)

You can change receivers and destinations in the UI while the proxy runs. The **identity** of a receiver or a destination comes only from the configuration file: the address (listen address, endpoint, protocol, load-balancing backends, Kafka brokers) and the credentials (TLS, headers, Kafka SASL). All other settings can change in the UI. See [Config reload and endpoint lock](config-reload.md).

Receivers (gRPC and HTTP; each can have more than one listener):
- Enable or disable a receiver. Change the maximum message size, and the topics and the consumer group of the Kafka receiver. The listen address comes from the file.
- When you disable a receiver, it stops accepting new connections. It completes the requests in progress (grace period, default 10 s). Then it closes the listener. When you change an address, the proxy starts the new listener first. Then it closes the old one in the same way. Thus there is no gap.
- Guard: Before you disable the last enabled receiver, the UI shows a warning, because the exporters will start to fail.

Destinations:
- Edit, remove, enable or disable (pause) a destination. Select the primary. Change the signals, the timeout, the queue, the retries, the compression and the fault injection. You can add only black hole destinations.
- When you pause a mirror, its queue keeps data up to its limit. Then the proxy drops data and counts it. When you pause or remove the primary, the next enabled destination becomes the primary. If there is no other destination, the proxy uses an implicit black hole (2.3) and answers success. The UI shows this clearly.
- An edit makes a new sender and replaces the old sender atomically. The old sender completes the sends in progress and empties its queue. When you remove a destination, the proxy drops its queue and counts the dropped data.
- A "test connection" button checks a configured destination step by step. See [Connection test](connection-test.md).

Implementation: A `runtime` manager owns the live set of receivers and senders behind an atomic snapshot. The pipeline reads the snapshot for each request. Thus changes never lock the hot path.

Source and persistence (decided): At start, the proxy **loads receivers and destinations from the configuration file**. You can then edit them in the UI, and you can **save them back to the file**.
- UI edits apply immediately, but they are not saved at first. The UI shows the configuration as "modified" and shows a diff against the file. It has the buttons **Save to config file** and **Discard (reload from file)**.
- Save writes the YAML atomically (a temporary file, then a rename). It keeps the previous version as `<config>.bak`. It edits the YAML node tree (`yaml.v3`). Thus comments, the sequence of keys and `${env:VAR}` references do not change. The proxy never writes expanded secret values into the file.
- **Autosave** (off by default): Use a checkbox in the UI or `config: { autosave: true }` in the file. Then the proxy saves each change to receivers, destinations and the answer mode immediately after it applies the change. The same `.bak` and comment rules apply. When you change the autosave setting, the proxy saves immediately, thus the file keeps the setting. Autosave never writes over edits that a person made to the file on disk. If this conflict occurs, autosave stops and the UI shows the reason (`autosave_error`) until you save or reload. When an autosave fails, the live change stays.
- If the file changed on disk after the proxy loaded it, Save shows the conflict. You can then write over the file or reload it.
- Read-only file (for example a Kubernetes ConfigMap or a read-only mount): Save is not available, and the UI shows the reason. **Download YAML** gives you the edited configuration. Apply it yourself, for example to the ConfigMap or the Helm values. Until then, the changes stay only until a restart.
- Without `--config` (only flags), Save asks for a path and writes a new file.

Safety: By default, the UI is available only on localhost. Remote access to the UI needs a token (**[guess]**), because a person with UI access can send telemetry to a different place.

API:
- `GET /api/v1/receivers`, `PUT /api/v1/receivers/{kind}` (the address cannot change), `POST /api/v1/receivers/{kind}/{enable|disable}`
- `GET /api/v1/destinations`, `POST /api/v1/destinations` (black hole only), `PUT/DELETE /api/v1/destinations/{name}` (the identity cannot change), `POST /api/v1/destinations/{name}/{enable|disable|test}`
- `GET /api/v1/config/file`: file status (path, writable or the reason why not, modified, diff against the file, autosave on or off, last autosave error)
- `POST /api/v1/config/save`, `POST /api/v1/config/reload`
- `PUT /api/v1/config/autosave` (`{"enabled": true|false}`)
- `GET /api/v1/config`: export of the effective configuration, with secrets hidden
