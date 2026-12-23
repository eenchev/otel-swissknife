# OpAMP agents

This page is about SwissKnife as an OpAMP server. SwissKnife can also be an agent of another OpAMP server: see [config from an OpAMP server](opamp-client.md).

OpAMP (Open Agent Management Protocol) lets a server see and manage OpenTelemetry agents: Collectors and SDKs. The proxy has an optional OpAMP server. When it is on, the **Agents** page shows each agent that connects:

- The instance id, the service name and version, the host and the OS.
- All identifying and non-identifying attributes of the agent description.
- The capabilities of the agent.
- The health of the agent and of each component, with the last error.
- The effective config (the config that the agent runs).
- The status of the last remote config: applying, applied or failed, with the error.
- The transport (WebSocket or plain HTTP), the connection time, the last message time, and if the agent is connected.

The proxy can also manage an agent:

- **Apply** sends a new config (YAML) to the agent. The agent must have the capability `AcceptsRemoteConfig`.
- **Restart** tells the agent to restart. The agent must have the capability `AcceptsRestartCommand`.

The proxy refuses the two calls for an agent without the capability (HTTP 409). For an agent without `AcceptsRemoteConfig`, the page shows no config editor and no **Apply**.

Before the proxy sends a config, it lints it with the [Collector config lint](collector-lint.md). If the lint finds an error, the proxy does not send the config (HTTP 422, with the errors). Warnings do not stop the send. This applies to the UI, the API and the MCP tool `set_opamp_remote_config`. An agent with the service name `otel-swissknife` is another SwissKnife: it takes sections of its own config file, and the proxy checks them in place of the lint ([what the server can set](opamp-client.md#what-the-server-can-set)).

Env refs such as `${env:BACKEND}` or `${BACKEND}` are for the agent: the agent reads them from its own environment when it loads the config. The proxy sends them as they are. It does not expand them from its own environment, and the lint does not check if they are set. The proxy cannot know the environment of the agent. The OpAMP server uses the `server` package of [opamp-go](https://github.com/open-telemetry/opamp-go).

## Turn on the server

The OpAMP server is off by default. Set `opamp.server.listen` to start it. The usual port is 4320. You can also use the flag `--opamp-listen`.

```yaml
opamp:
  server:
    listen: 0.0.0.0:4320
    # Optional: the agents must send one of these bearer tokens.
    tokens: ["${env:OPAMP_TOKEN}"]
    # Optional: wss:// and https://, with optional mTLS (as ui.tls).
    # tls: { cert_file: /certs/tls.crt, key_file: /certs/tls.key }
    max_agents: 1000     # the most agents in the list (default 1000)
    forget_after: 1h     # remove agents that are disconnected for this time (default 1h)
```

- The agents connect to the path `/v1/opamp`. The server accepts WebSocket (`ws://`, `wss://`) and plain HTTP (`http://`, `https://`) on the same port.
- `tokens` is optional. When you set it, an agent must send the header `Authorization: Bearer <token>`. An agent with no token or a wrong token gets HTTP 401. Use `${env:NAME}` or `${file:/path}` for the tokens (see [credentials](credentials.md)). `GET /api/v1/config` shows the tokens as `<redacted>`.
- Without `tokens`, each client that can connect can show as an agent, and it can get the remote config of an agent when it sends the instance uid of that agent. On an address that is not loopback, the proxy logs a warning.
- Without `tls`, OpAMP is plaintext. Use `tls`, or keep the port in a private network.
- The OpAMP settings come only from the configuration file. A change needs a restart of the proxy. A config reload does not change them.

## Point a Collector at the proxy

The `opamp` extension of the Collector reports the description, the health and the effective config. It does not accept remote configs or restarts. Thus the **Agents** page shows the Collector, but **Apply** and **Restart** are not available.

```yaml
extensions:
  opamp:
    server:
      ws:
        endpoint: ws://otel-swissknife:4320/v1/opamp
        headers:
          Authorization: "Bearer ${env:OPAMP_TOKEN}"
        tls:
          insecure: true
    capabilities:
      reports_effective_config: true
      reports_health: true

service:
  extensions: [opamp]
```

For plain HTTP, use `http:` in place of `ws:`, with `endpoint: http://otel-swissknife:4320/v1/opamp`. A plain HTTP agent gets a remote config or a restart only on its next poll.

## Manage a Collector with the supervisor

To send configs and restarts, run the Collector under the OpAMP supervisor (`opampsupervisor`). The supervisor starts the Collector and connects to the proxy for it.

```yaml
server:
  endpoint: ws://otel-swissknife:4320/v1/opamp
  headers:
    Authorization: "Bearer ${env:OPAMP_TOKEN}"
  tls:
    insecure: true

capabilities:
  accepts_remote_config: true
  accepts_restart_command: true
  reports_effective_config: true
  reports_health: true
  reports_available_components: true

agent:
  executable: /otelcol-contrib

storage:
  directory: /var/lib/otelcol/supervisor
```

The remote config is the full Collector config. The supervisor merges it with its own settings (for example the `opamp` extension of the Collector). Then it restarts the Collector with the new config.

When the Collector does not start with the new config, the agent shows the remote config status `failed` and the error of the supervisor. Send a good config to recover.

The supervisor image (`otel/opentelemetry-collector-opampsupervisor`) does not contain a Collector. Copy one into your image:

```dockerfile
FROM otel/opentelemetry-collector-contrib:0.167.0 AS col
FROM otel/opentelemetry-collector-opampsupervisor:0.167.0
COPY --from=col /otelcol-contrib /otelcol-contrib
```

The example `examples/opamp/supervisor.yaml` is a full supervisor config. We tested it with the supervisor and the Collector 0.167.0: health, effective config, a remote config, a config that fails, and a restart.

## Use the Agents page

1. Open **Agents** from the ⚙ menu. The list shows each agent with a health pill, the name, the version, the host, the last message time and the capabilities of the agent. The Capabilities column shows one pill for each thing that the agent can take: `config` (blue) and `restart` (yellow). An agent that can take neither shows a grey `reports` pill. The full capability list shows when you hover on the column. On a phone, the list shows only the health, the name and the last message time.
2. Click an agent to open its details. On a narrow screen, the details cover the list. Click **Back to the list** to close them.
3. To change the config, edit the text in **Remote config**. The editor underlines Collector config problems, as on the **Test a Collector** page (see [collector config lint](collector-lint.md)).
4. Click **Apply**. **Apply** is off while the lint runs and while the config has lint errors. The hint next to it tells why. The status changes to `applying`, then to `applied` or `failed`. For `failed`, a red box shows the error of the agent.
5. To restart the agent, click **Restart** next to the health pill at the top of the detail. The page shows the time when it sent the restart, or that the restart waits for the next poll.

**Apply** and **Restart** are off while the agent is offline.

The first text of the editor is the last remote config that the proxy sent, or else the effective config of the agent.

The health pill is `healthy`, `unhealthy`, `no health yet` (the agent has the capability `ReportsHealth`, but sent no health), `no health data` (grey: the agent does not report its health) or `offline`. A WebSocket agent is offline when its connection closes. A plain HTTP agent is offline when it sends no message for 90 s. **Connected** is the start of the connection: for a plain HTTP agent, the first poll after it was offline.

## How it works

- The registry is in memory. It keeps at most `max_agents` agents. When it is full, a new agent removes the agent with the oldest last message. An agent that is disconnected for longer than `forget_after` is removed.
- Agents send only the fields that changed. When the proxy does not know an agent (for example after a restart of the proxy), or a sequence number is missing, the proxy asks the agent for its full state.
- **Apply** keeps the config with its SHA-256 hash. A WebSocket agent gets it at once. The proxy also adds the config to each answer until the agent reports the status of this hash. Thus a plain HTTP agent gets it on its next poll.
- **Restart** goes to a WebSocket agent at once. For a plain HTTP agent, the command waits for the next poll (`restart_pending`).

## API

- `GET /api/v1/opamp/agents`: `{enabled, address, agents}`. `enabled` is false when the server is off.
- `GET /api/v1/opamp/agents/{id}`: one agent with `effective_config` and `remote_config`.
- `PUT /api/v1/opamp/agents/{id}/config` with `{"config": "<YAML>"}`: send a remote config.
- `POST /api/v1/opamp/agents/{id}/restart`: send a restart command.

The `{id}` is the instance id, with or without the dashes. The agent routes give 404 when the server is off or the agent is not known.

## MCP tools

The [MCP server](mcp.md) has the read tools `list_opamp_agents` and `get_opamp_agent`. It has the write tools `set_opamp_remote_config` and `restart_opamp_agent`. The write tools are destructive: a bad config can stop the pipelines of the agent. With `read_only: true`, the write tools are not available.

## Metrics

- `otel_swissknife_opamp_agents{state="connected|disconnected"}`: the agents in the registry.
- `otel_swissknife_opamp_messages_total`: the messages from the agents.

The dashboard row **OpAMP agents** shows them (see [dashboards](dashboards.md)).

## Kubernetes

The Helm chart has `opamp.enabled`. It sets `--opamp-listen` and adds the `opamp` port (4320) to the container and the Service. Put the tokens and the TLS settings in `config.opamp`. See the [chart README](../charts/otel-swissknife/README.md).
