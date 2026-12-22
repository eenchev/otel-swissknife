# Config from an OpAMP server

SwissKnife can be an agent of an OpAMP server. The server then sends a part of the config, and SwissKnife applies it. This is the OpAMP client. It uses the standard OpAMP protocol, with no extension.

The OpAMP client is off by default. Only the config file can turn it on. The UI, the API and the MCP tools cannot turn it on, and cannot change the address of the server.

This page is about SwissKnife as an agent. To manage Collectors and SDKs with SwissKnife as the server, see [OpAMP agents](opamp.md).

## Turn on the client

```yaml
opamp:
  client:
    enabled: true
    endpoint: wss://opamp.example.com/v1/opamp
    headers: { authorization: "Bearer ${env:OPAMP_SERVER_TOKEN}" }
    # tls: { ca_file: /certs/ca.crt, cert_file: /certs/tls.crt, key_file: /certs/tls.key }
    poll_interval: 30s
```

| Key | Default | Function |
|---|---|---|
| `enabled` | `false` | Turns on the client. |
| `endpoint` | none | The URL of the server, with its path: `ws://` or `wss://` for WebSocket, `http://` or `https://` for plain HTTP. Do not put a user or a password in the URL. |
| `headers` | none | Headers of each connection, for example the credentials. Use `${env:NAME}` or `${file:/path}` ([credentials](credentials.md)). |
| `tls` | none | The CA and the client certificate for `wss://` and `https://`. |
| `poll_interval` | `30s` | The time between two polls of plain HTTP, and between two heartbeats of WebSocket. From 1 s to 1 h. |

A change of these keys needs a restart. The client works in the `standalone` and `main` [roles](roles.md). The `ingestor` and `analyzer` roles refuse it: they get their settings from Main.

If the server does not answer, SwissKnife starts and works with its last config. The client tries to connect again.

## What the server can set

The remote config is YAML with sections of the SwissKnife config file. The server can set only these sections:

| Section | Function |
|---|---|
| `response_mode` | The answer that the clients get ([forwarding](forwarding.md)) |
| `service_attributes` | The attributes that name a service ([service attributes](service-attributes.md)) |
| `processors` | The transforms and filters ([OTTL steps](transforms-and-filters.md)) |
| `sampling` | Head and tail sampling of the forwarded traces ([sampling](sampling.md)) |
| `limits` | The backend limits of the checks ([limits](limits.md)) |
| `duplicates` | The duplicate detector ([duplicates](duplicates.md)) |
| `clock_skew` | The clock skew detector ([clock skew](clock-skew.md)) |
| `self_metrics` | The groups of the own metrics ([self-metrics](self-metrics.md)) |
| `telemetry` | Only `logs.level`, `logs.format`, `logs.otlp_disabled`, `metrics.interval` and `metrics.otlp_disabled` |

An example of a remote config is [`examples/opamp/remote.yaml`](../examples/opamp/remote.yaml):

```yaml
response_mode: async
sampling:
  head: { sampling_percentage: 25 }
limits:
  max_attributes: 128
```

All other sections stay in the config file: the receivers, the destinations, the captures, the storage, the addresses, the credentials and the TLS settings. Thus the OpAMP server cannot send your telemetry to another place. A config with another section fails, with the name of the section.

Other rules:

- A Collector config fails. SwissKnife does not translate it. The error tells that it is a Collector config.
- References such as `${env:NAME}` and `${file:/path}` fail: with them, the server could read the environment and the files of the process. To write the text `${...}` in an OTTL step, write `$${...}`.
- Send one file. Its name has no function. A config with two files fails.
- The largest config is 1 MiB.

## Managed sections

A section that is in the last applied config is **managed**:

- The UI shows the note "Managed by OpAMP", and its controls are off.
- The API and the MCP tools refuse a change with HTTP 403.
- **Save to config file** and autosave do not write the section: the file keeps its own value.

The other sections do not change, and you can still edit them.

When the server sends a config without a section that it managed before, the section goes back to the value of the config file. An empty config gives back all sections.

A [reload](config-reload.md) of the config file keeps the managed sections. If they do not fit the new file, the reload fails and changes nothing.

## Apply, fail and try again

SwissKnife checks the complete config first, and then applies it all or nothing. The server gets the result as the standard OpAMP status of the remote config:

| Status | Meaning |
|---|---|
| `APPLYING` | SwissKnife checks and applies the config. |
| `APPLIED` | The config is in force. |
| `FAILED` | Nothing changed. The error message tells why. |

- After `FAILED`, the previous settings stay in force. Send a corrected config.
- An error that can go away by itself, for example a storage error, also gives `FAILED`. The client tries the same config again at each `poll_interval`, until it is applied or a new config comes.

SwissKnife also reports its health and its effective config: the config that runs now, with the secrets redacted.

## Restarts

SwissKnife keeps its agent identity (the instance UID) and the last applied config:

- `standalone`: in the file `opamp-client.json` in `storage.data_dir`. Without `data_dir`, a restart makes a new agent, and the config file applies until the server sends the config again.
- `main`: in the shared storage, at `opamp/v1/<tenant>/client.json`.

After a restart, SwissKnife applies the kept config before it receives data. It does not wait for the server. Thus no request goes through without, for example, a redaction step of the server. If the kept config does not work any more, SwissKnife writes an error to its log and uses the config file until the server sends a config.

## In a distributed setup

Main is the agent for the complete cluster. The server sees one agent, not one for each process.

1. The server sends a config to Main.
2. Main asks each running ingestor and analyzer to check it ([preflight](cluster.md#preflight)). If one of them rejects it, the status is `FAILED` with the name of the instance and its reason, and nothing is published.
3. Main publishes the settings for the ingestors and for the analyzers. If the second publish fails, Main publishes the earlier settings again.
4. Each instance applies the settings in one `status_interval`. Look at the state of each instance on **Cluster › Settings**.

`APPLIED` means that all running instances accepted the config and that it is published. It does not wait until each instance applied it.

- The audit shows these publishes with the actor `opamp` ([publish and audit](cluster.md#publish-and-audit)).
- Main uses `self_metrics` and `telemetry` also for itself.
- An instance can have an [override](cluster.md#settings-from-main) of a managed section from before. The override stays on top of the settings of the server. You can remove it, but you cannot set a new one.
- With [high availability](high-availability.md), only the leader connects. The next leader is the same agent, with the same identity and the same config.

## UI, API and MCP

- The **Settings** page has the card **OpAMP client**: the connection, the server, the agent id, the last config with its error, and the managed sections.
- `GET /api/v1/opamp/client` gives the same data.
- The MCP tool `get_opamp_client` gives the same data to an AI agent.

## Metrics

The group `opamp_client` of the [self-metrics](self-metrics.md) is off by default. Turn it on in `self_metrics.groups`.

| Metric | Meaning |
|---|---|
| `otel_swissknife_opamp_client_connected` | 1 while the client is connected |
| `otel_swissknife_opamp_client_connection_failures_total` | Failed connections |
| `otel_swissknife_opamp_client_configs_total{result}` | Configs by result: `applied` or `failed` |
| `otel_swissknife_opamp_client_managed_sections` | The number of managed sections |

The dashboards have a row for the group ([dashboards](dashboards.md)).

## Security

- The person who controls the OpAMP server can change the managed sections. For example, they can add a filter that drops data, or remove a redaction step. Use only a server that you trust.
- Use `wss://` or `https://`. With `ws://` or `http://`, a person on the network can read and change the config and the headers.
- The client sends the headers only to `endpoint`. It does not follow redirects.
- The secrets in the effective config are redacted. The server can read the other values, for example addresses and OTTL steps.

## Use SwissKnife as the server

One SwissKnife can be the OpAMP server of another one. Start the server with `opamp.listen` ([OpAMP agents](opamp.md)) and set `opamp.client.endpoint` of the other one to `ws://<server>:4320/v1/opamp`. The **Agents** page then shows the agent `otel-swissknife`. For this agent, **Remote config** takes the sections of this page and not a Collector config.

## Troubleshooting

- **The card shows "not connected"**: read the error on the card. Make sure that `endpoint` has the full path, usually `/v1/opamp`.
- **The error is about a redirect**: set the final URL in `endpoint`.
- **`FAILED` with "did not answer"**: an ingestor or an analyzer runs but did not answer the check in `shared_storage.preflight_timeout`. The client tries again.
