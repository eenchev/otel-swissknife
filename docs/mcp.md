# MCP server

`otel-swissknife-mcp` is a Model Context Protocol (MCP) server. It gives an AI agent (for example Claude) tools to examine the OTLP flow of a running proxy, and to change the proxy.

The MCP server is a separate program. It calls the HTTP API of the proxy. Thus you can run it on your computer, or as a sidecar container next to the proxy.

```
MCP client (agent) --MCP--> otel-swissknife-mcp --HTTP API--> otel-swissknife
```

## Start

Streamable HTTP, for a sidecar or a shared server:

```bash
otel-swissknife-mcp --config mcp.yaml
```

Standard input and output, for an agent on your computer:

```bash
otel-swissknife-mcp --stdio --proxy-url http://127.0.0.1:8080
```

An example client configuration for stdio:

```json
{
  "mcpServers": {
    "otel-swissknife": {
      "command": "otel-swissknife-mcp",
      "args": ["--stdio", "--proxy-url", "http://127.0.0.1:8080", "--read-only"]
    }
  }
}
```

## Protocol

The MCP server uses MCP protocol version `2026-07-28`, the newest version of the [MCP specification](https://modelcontextprotocol.io/specification/2026-07-28). It also accepts clients of the older versions `2025-11-25`, `2025-06-18`, `2025-03-26` and `2024-11-05`.

- **Stateless HTTP**: The HTTP transport has no sessions and no `Mcp-Session-Id` header. Each POST is one full request. A GET to the MCP path gets 405. A client of version `2026-07-28` can call `server/discover` to find the versions and the capabilities. A client of an older version connects with `initialize`.
- **Structured results**: A tool that gets a JSON object from the API gives it as `structuredContent` and as text. A tool that gets a JSON array gives it as text only, because older clients accept only an object in `structuredContent`.
- **Strict arguments**: The input schema of each tool refuses arguments that the tool does not know. Such a call is a tool error.
- **Cache hints**: The lists `resources/list` and `server/discover` have `ttlMs` 300000 (5 minutes). `tools/list` and a read of the OpenAPI resource have `ttlMs` 60000 (1 minute), because the tools change with the [rights](#tools-and-rights). The `cacheScope` is `private`, because the results are behind the client authentication.
- **Trace context**: When a request has `traceparent` in `_meta` (and optionally `tracestate` and `baggage`), the MCP server sends these values as HTTP headers to the API of the proxy. The log line of a failed tool shows the `trace_id`.
- **Server info**: The server gives its name, title, version, website and icon.

The MCP server does not use the deprecated features of `2026-07-28`: logging, sampling, roots and the HTTP+SSE transport.

The flags `--listen`, `--proxy-url`, `--read-only`, `--tools-allow`, `--tools-deny`, `--log-level` and `--log-format` replace the values of the config file. `--list-tools` shows the tools that the configuration keeps, and their groups. `--version` shows the version.

## Configuration

All fields are optional. The values below are the defaults. Every value can be a reference to an environment variable or a file (see [Credentials](credentials.md)).

```yaml
listen: 127.0.0.1:8090     # the HTTP address
path: /mcp                 # the MCP endpoint
allowed_hosts: []          # host names for the Host header (see Security, "DNS rebinding")
read_only: false           # true: no tools that change the proxy
tools:                     # see "Choose the tools"
  allow: []                # keep only these tools or groups (empty: all)
  deny: []                 # then remove these tools or groups
proxy:
  url: http://127.0.0.1:8080   # the UI and API address of the proxy
  username: ""                 # basic auth of the proxy (ui.auth.basic)
  password: ""
  timeout: 30s                 # for one API call
  tls:                         # for an https URL
    ca_file: ""                # the CA of the proxy certificate
    cert_file: ""              # a client certificate, for mTLS
    key_file: ""
    insecure_skip_verify: false
auth:
  tokens: []                   # bearer tokens of the MCP clients, with a role
  basic: { users: [] }         # users with a password and a role (basic auth)
  oauth:                       # optional: OAuth 2.1 access tokens (see "OAuth")
    issuer: ""                 # the authorization server
    resource: ""               # the URL that the clients use for the MCP endpoint
    audience: ""               # empty: resource
    scopes: []                 # a token must have all of them
    roles: {}                  # a claim of the token gives the role
    user_claim: ""             # the user name for the audit (empty: sub)
  no_auth: false
tls:                           # optional: serve MCP over HTTPS
  cert_file: /secrets/mcp/tls.crt
  key_file: /secrets/mcp/tls.key
  client_ca_file: ""           # optional: mTLS for the MCP clients
  client_cert: require         # require or optional
metrics:
  path: /metrics
  enabled: true
  auth:                        # optional: credentials of the scraper
    tokens: []                 # bearer tokens, only for the metrics path
  groups:
    runtime: false             # true: also the go_ and process_ metrics
logs:                          # on stderr
  level: info                  # debug, info, warn or error
  format: text                 # text or json
```

The example [`examples/mcp/mcp.yaml`](../examples/mcp/mcp.yaml) is a sidecar configuration.

## Choose the tools

The MCP server selects its tools at the start. An agent sees only these tools. Use this to give an agent only the tools for its task.

- `tools.allow`: The server keeps only these tools. An empty list keeps all tools.
- `tools.deny`: The server then removes these tools.
- `read_only: true`: The server also removes the group `write`.

Each entry is the name of a tool or the name of a group. Each tool is in one area group and in one or more kind groups.

| Group | Tools |
|---|---|
| `read` | The tools that do not change the proxy. |
| `write` | The tools that change the proxy. |
| `destructive` | The write tools that remove data or stop a flow. |
| `network` | The tools that connect to systems outside the proxy. |
| `stats` | Statistics, request records, filter fields and readiness. |
| `capture` | Captures, captured items, the capture store, traces, profiles and span metrics. |
| `pipeline` | Receivers, destinations and the pipeline map. |
| `analysis` | Cardinality, checks, clock skew, duplicates, OTel Arrow sizes and PII. |
| `processing` | Transforms and filters, forwarding sampling, backend limits and the pipeline simulation. |
| `config` | Settings, the self-metric groups, the config file, the Collector config, lint and the API schema. |
| `send` | The Composer, replays and load tests. |
| `opamp` | The OpAMP agents. |
| `cluster` | Main only: the instances, their health and the archive partitions of a distributed setup. |

The server does not start when an entry is not a tool or a group, or when no tool is left.

Example: only captures and statistics, without the tools that remove data:

```yaml
tools:
  allow: [capture, stats]
  deny: [destructive]
```

The flags `--tools-allow` and `--tools-deny` and the environment variables `OSK_MCP_TOOLS_ALLOW` and `OSK_MCP_TOOLS_DENY` replace the lists of the config file. They are comma-separated lists. A flag replaces its environment variable.

```bash
otel-swissknife-mcp --stdio --tools-allow capture,stats --tools-deny destructive --list-tools
```

To see all tools with their groups, run `otel-swissknife-mcp --list-tools` without a config file.

## Authentication

### MCP clients to the MCP server

Each client has a role: `read` (only the read tools) or `write` (all tools). See [Roles of the MCP clients](mcp-roles.md), also for sign-in with SAML.

- **Bearer tokens**: A client sends `Authorization: Bearer <token>`. Write the tokens in `auth.tokens`, as references to files or environment variables. A token must have at least 16 characters. A request without a valid token gets 401.
- **Basic auth**: A client sends a user name and a password. Write the users in `auth.basic.users` (see [Basic auth](mcp-roles.md#basic-auth)). Use it only with HTTPS.
- **OAuth**: Set `auth.oauth`. The MCP server then accepts the JWT access tokens of an authorization server (see [OAuth](#oauth)). The tokens of `auth.tokens` also stay valid.
- **mTLS**: Set `tls.client_ca_file`. A client must then show a certificate that this CA signed.
- **No authentication**: The MCP server does not start on an address that is not on the loopback interface (`127.0.0.1`, `::1`, `localhost`) without tokens, users or OAuth. To accept this, set `auth.no_auth: true`. Use it only when a network policy keeps other clients out.

The stdio transport has no client authentication, because only the program that starts the MCP server can use it.

`/healthz` and the OAuth metadata do not need a token. The metrics path needs one when `metrics.auth` is set (see [Metrics](#metrics)).

### OAuth

With `auth.oauth`, the MCP server is an OAuth 2.1 resource server, as the [MCP authorization specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization) tells. An MCP client that supports OAuth then gets a token from your authorization server (for example Keycloak, Okta, Entra ID or Auth0) without a manual step.

```yaml
auth:
  oauth:
    issuer: https://idp.example.com/realms/otel
    resource: https://mcp.example.com/mcp
    scopes: [osk:mcp]
```

1. The MCP server shows the protected resource metadata (RFC 9728) at `/.well-known/oauth-protected-resource` and at the same path followed by the path of `resource` (for example `/.well-known/oauth-protected-resource/mcp`). The metadata gives `resource`, the issuer and the scopes.
2. A request without a valid token gets 401. The `WWW-Authenticate` header gives the URL of the metadata (`resource_metadata`) and the scopes.
3. The MCP server checks each token: the signature (with the keys of the issuer, from OIDC discovery), the issuer, the audience (`aud` must contain `audience`), the expiry and the scopes (`scope` or `scp`). A token without a necessary scope gets 403 with `error="insufficient_scope"`.
4. `roles` gives the token the `read` or the `write` role from a claim (see [OAuth roles](mcp-roles.md#oauth-roles)). Without `roles`, every valid token has the `write` role.

- `issuer` and `resource` must be `https` URLs. `http` is possible only on the loopback interface, for tests.
- `resource` is the URL that the clients use, also when a load balancer or an ingress is in front of the MCP server.
- The MCP server finds the keys of the issuer at the first token. Thus, an issuer that is not available does not stop the start. While the issuer is not available, a request gets 503.
- The MCP server does not send the token of the client to the proxy. It uses its own credentials (`proxy.username`, `proxy.password` and `proxy.tls`).

### MCP server to the proxy

The link between the MCP server and the proxy can have authentication and mTLS. The two are optional.

1. **Basic auth**: Turn on `ui.auth.basic` in the proxy (see [UI sign-in](ui-auth.md)). Make a user for the MCP server. Set `proxy.username` and `proxy.password` in the MCP config.
2. **TLS and mTLS**: Set `ui.tls` in the proxy. Set `proxy.url` to `https://...` and `proxy.tls` in the MCP config.

Proxy config:

```yaml
ui:
  listen: 0.0.0.0:8080
  tls:
    cert_file: /secrets/ui-tls/tls.crt
    key_file: /secrets/ui-tls/tls.key
    client_ca_file: /secrets/ui-tls/ca.crt   # mTLS: clients need a certificate
    client_cert: require                     # or optional
  auth:
    basic:
      users:
        - { username: mcp, password: "${file:/secrets/mcp/proxy-password}" }
```

MCP config:

```yaml
proxy:
  url: https://127.0.0.1:8080
  username: mcp
  password: ${file:/secrets/mcp/proxy-password}
  tls:
    ca_file: /secrets/mcp-tls/ca.crt
    cert_file: /secrets/mcp-tls/tls.crt
    key_file: /secrets/mcp-tls/tls.key
```

With `client_cert: require`, every client of the UI and the API needs a certificate: browsers, probes and scrapers too. Kubernetes HTTP probes do not send a certificate. Use TCP probes, or `client_cert: optional` together with `ui.auth`. With `optional`, a client without a certificate can connect, and the sign-in protects the API. A certificate that a client shows must be valid.

The proxy and the MCP server read a renewed certificate and key from the files at the next connection. A restart is not necessary.

## Tools

Each tool is one call to the API of the proxy (see [UI and API](ui-and-api.md)). The answer is the JSON of the API (see [Protocol](#protocol)). An error of the proxy (for example 404) is a tool error with the message of the proxy.

Read tools (always available):

| Tool | Function |
|---|---|
| `get_api_schema` | The [OpenAPI schema](openapi.md) of the API. With no arguments: the paths, their operations and summaries, and the schema names. With `path`: the operations of one path. With `schema`: one schema. |
| `get_overview` | Counts and rates of each signal, the receivers and the destinations. Start here. |
| `get_signal_stats`, `get_attribute_stats` | Statistics and attribute keys of one signal. |
| `get_stats_history` | The [stats history](stats-history.md) of one signal: points of 1m or 1h, the totals and the top lists of a range, also after the raw items expired. |
| `list_requests` | The recent export requests of a signal, with the answers of the destinations. |
| `list_receivers`, `list_destinations` | The receivers and destinations, with state and counters. The secrets are redacted. |
| `get_destination_batches` | The recent batches of a destination, with the backend's answer to each batch (see [Compression and batching](batching.md)). |
| `list_captures`, `get_capture_items`, `get_capture_rows`, `get_capture_groups`, `get_capture_item` | The captures and their items. The live tail of a signal is `tail-traces`, `tail-metrics` or `tail-logs` (on Main, a sample that is some seconds old). Filter by text, service, name, trace ID, backend answer, errors or a time window (`from`, `to`). Page with `before` and `after`. The answers have `rate` and `notes` for a fast feed. `get_capture_rows` gives short rows, and `get_capture_groups` counts the recent items by service and name. See [Item feed](item-feed.md). |
| `get_storage` | What the store holds: the type, encryption, the writer identity, the items, segments, size and time range of each stored capture and of each of its partitions, the raw retention and the size of each step of the stats history (see [storage](storage.md#data-in-the-store)). |
| `diff_captures` | Compare two captures or time windows: missing and new attributes and names, and changed cardinality (see [Capture diff](capture-diff.md)). |
| `check_contract` | Check a capture against a [telemetry contract](contracts.md): pass, fail or skip for each rule, with the items that violate it. |
| `get_contract_registry` | Show the Weaver registry that registry rules use (`contracts.registries`): paths and counts. |
| `get_capture_bundle` | A capture as one bundle, with stats and with sensitive values masked (see [Capture bundles](bundles.md)). |
| `get_trace` | All spans of one trace, with the related logs. |
| `get_profile_functions` | The functions of the captured profiles of one sample type, with the self and total values (see [Profiles](profiles.md)). |
| `get_profile_flame` | The stacks of the captured profiles of one sample type, merged into a flame graph, of all items or of one item (see [Profiles](profiles.md)). |
| `get_cardinality`, `get_cardinality_metric`, `get_checks` | Metric cardinality, the attributes and top values of one metric, and the problems that the schema and limit checks found. |
| `get_signal_meta` | The fields, operators and item types that a capture filter of a signal can use. Read it before `create_capture`. |
| `get_pipeline_draft` | Get the live pipeline as draft YAML for `simulate_pipeline` (see [Pipeline simulation](pipeline-simulation.md)). |
| `simulate_pipeline` | Run captured items through the live and a draft pipeline, in memory, with counts and reasons for each stage and destination. |
| `simulate_tail_sampling` | Run Collector tail_sampling policies on captured traces (see [Tail-sampling policies](tail-sampling.md)). |
| `preview_span_metrics` | The calls, errors and duration percentiles that the Collector spanmetrics connector makes from captured spans, with the series count and the connector YAML (see [Span-metrics preview](span-metrics.md)). |
| `get_sampling` | The head and tail sampling of the forwarded traces (see [Sampling](sampling.md)). |
| `get_clock_skew` | The services whose clocks do not agree with the proxy (see [Clock-skew detector](clock-skew.md)). |
| `get_pipeline_map` | The live map of the flows from the services, through the senders, to the receivers and destinations (see [Pipeline map](pipeline-map.md)). |
| `get_duplicates` | The services that send the same items more than one time (see [Duplicate detector](duplicates.md)). |
| `get_arrow_sizes` | The Arrow bytes and the OTLP bytes of the same data, for the OTel Arrow receiver and destinations (see [OTel Arrow](arrow.md)). |
| `list_opamp_agents`, `get_opamp_agent` | The Collectors and SDKs that connect over OpAMP, and one agent with its health and effective config (see [OpAMP agents](opamp.md)). |
| `get_opamp_client` | The proxy as an agent of an OpAMP server: the connection, the last config and the sections that the server manages (see [OpAMP client](opamp-client.md)). A tool that changes a managed section gets an error. |
| `get_cluster`, `list_instances`, `get_instance`, `list_partitions`, `list_command_audit` | Main only: the instance counts by role and health, the instance boots a page at a time, one instance with all its boots, each archive partition with its lease and backlog, and the audit records of the commands of Main (see [cluster status](cluster.md)). |
| `list_finding_snapshots` | Main only: the state of the committed findings of each partition: time, marks and checkpoints, usage of the caps ([durable findings](analyzer.md#durable-findings)). |
| `get_cluster_settings`, `get_ingestor_settings`, `list_settings_changes`, `set_cluster_settings`, `set_ingestor_settings` | Main only: the desired settings of the ingestors, the state of each ingestor, the audit of the changes, and new versions of the settings (see [Settings from Main](cluster.md#settings-from-main)). |
| `get_analyzer_settings`, `get_analyzer_overrides`, `set_analyzer_settings`, `set_analyzer_overrides` | Main only: the detector settings of the analyzers (limits, duplicates, clock skew) and the state of each analyzer (see [Settings of the analyzers](cluster.md#settings-of-the-analyzers)). |
| `get_pii_findings` | The personal data and secrets that the scanner found (see [PII scanner](pii.md)). |
| `get_limits` | The backend limits that the checks use (see [Backend limits](limits.md)). |
| `get_processors`, `preview_processors` | The OTTL transforms and filters, and a test of draft steps on captured items. |
| `get_settings`, `get_config_file`, `get_live_config` | Settings, config file status, and the config that runs now (YAML, secrets redacted). On Main, `get_live_config` with `instance` gives the config of an ingestor or an analyzer. |
| `list_replays`, `get_replay`, `list_loads`, `get_load` | The replays and the load tests, and the state of one run. |
| `list_compose_templates`, `get_compose_template`, `compose_from_capture`, `list_compose_results` | The Composer: OTLP/JSON from a template or from captured items, to change and give to `send_otlp`, and the results of the newest sends (see [Resend and composer](resend-and-composer.md)). |
| `get_self_metric_groups` | The self-metric groups, and if each group is on (see [Self-metrics](self-metrics.md)). |
| `get_self_telemetry` | The log level and format, the OTLP export switches and interval, and the export targets of the config (see [Operations](operations.md#change-the-settings-while-the-proxy-runs)). |
| `get_health` | The health of the proxy process itself: ready, version, start time, memory and the inspection queue (see [Health](health.md)). |
| `get_readiness` | If the proxy accepts OTLP (`/readyz`): `ready`, the reason, and the state of each receiver. |
| `get_config_file_redacted` | The config file as `save_config` writes it, with the secrets redacted. |
| `get_collector_config` | An OpenTelemetry Collector config made from the live settings, with notes and lint findings (see [Collector config generator](collector-config-generator.md)). |
| `lint_collector_config`, `lint_ottl` | Check a Collector config or OTTL (see [Collector config lint](collector-lint.md)). With `target`, check the config for one Collector release. With `validate`, also run `otelcol validate` (the proxy needs `--otelcol-validate`). |
| `list_collector_targets` | The Collector distributions and releases that `lint_collector_config` can check for, and if `validate` is available (see [Collector compatibility](collector-compatibility.md)). |
| `test_destination` | Check the connection to a destination (see [Connection test](connection-test.md)). |

Write tools (only for clients with the [`write` role](mcp-roles.md); not available when `read_only: true`, or when `tools.deny` contains `write`):

| Tool | Function |
|---|---|
| `create_capture`, `update_capture`, `capture_action`, `delete_capture` | Make, change, pause, resume, clear and delete captures. |
| `import_capture_bundle` | Add a capture bundle as a new paused capture. |
| `add_blackhole`, `update_destination`, `destination_action`, `delete_destination` | Add a black hole, change the settings of a destination (for example the retry times, or the routing and the DNS interval of a load-balancing destination), enable, disable or remove it. The endpoint and the credentials cannot change (see [Config reload](config-reload.md)). |
| `update_receiver` | Change the settings of a receiver (request size, Arrow streams, CORS). |
| `receiver_action` | Enable or disable a receiver. |
| `set_processors` | Replace the OTTL transforms and filters. |
| `set_sampling` | Replace the head and tail sampling of the forwarded traces. |
| `set_clock_skew_settings`, `reset_clock_skew` | Set the clock-skew thresholds, and forget the clock-skew rows. |
| `reset_pipeline_map` | Forget the flows of the pipeline map. |
| `set_duplicate_settings`, `reset_duplicates` | Set the duplicate window, and forget the duplicate rows. |
| `reset_arrow_sizes` | Set the OTel Arrow size counts to zero. |
| `set_opamp_remote_config`, `restart_opamp_agent` | Send a remote config to an OpAMP agent, and restart it. Only for agents with the capability. |
| `redact_pii`, `reset_pii` | Add a redact step for a PII finding, and forget the PII rows. |
| `set_limits` | Replace the backend limits (see [Backend limits](limits.md)). |
| `update_settings`, `reset_stats` | Change the settings, and set the counters of a signal to zero. |
| `delete_stats_history` | Remove the [stats history](stats-history.md) of all signals. |
| `start_load`, `stop_load` | Start and stop a load test of a composed request (see [Load generator](load-generator.md)). |
| `start_replay`, `stop_replay` | Replay a capture to a configured destination (see [Record and replay](replay.md)). |
| `compare_destinations` | Send the same captured items to 2 to 8 destinations and compare the answers (see [Compare destinations](compare-destinations.md)). |
| `send_otlp` | Send a composed OTLP request to a configured destination. |
| `reload_instance` | Main only: make one ingestor or analyzer read its config file again (see [cluster status](cluster.md#commands-from-main)). |
| `reload_config`, `save_config`, `set_config_autosave` | Reload or save the config file, and turn `config_file.autosave` on or off. |
| `set_self_metric_groups` | Turn self-metric groups on or off. A group that is not in `groups` goes back to its default. |
| `set_self_telemetry` | Change the log level or format, turn the OTLP export of the own logs or metrics on or off, or set the metrics interval. The export targets stay as the config has them. |
| `reset_cardinality`, `reset_checks`, `reset_requests` | Forget the cardinality data, the check findings of a signal, and the request records of a signal. |

On Main, `test_destination`, `get_destination_batches`, `start_load`, `start_replay` and `compare_destinations` run on one ingestor. The `instance` argument selects the ingestor (see [Commands from Main](cluster.md#commands-from-main)). Each ingestor numbers its own runs. Thus give `instance` also to `get_load`, `stop_load`, `get_replay` and `stop_replay`.

When a client connects, the MCP server reads the role of the proxy. The instructions for the agent then tell how to work with that role. On Main, they explain the instances, the live tail and the state of a settings change.

The tools have MCP annotations. Read tools are `readOnlyHint`. Tools that remove data or stop a flow are `destructiveHint`. Tools that connect to systems outside the proxy are `openWorldHint`. A client can ask the user before it calls such a tool.

## Tools and rights

The tool list shows only the tools that work for the MCP server:

- **Standalone**: no tools of the group `cluster`, because the proxy has no cluster.
- **Main**: all tools that read, the cluster tools too. A tool that changes the ingestors or the analyzers is in the list only when the user of `proxy.username` has the right for it:

| Right in the config of Main | Tools |
|---|---|
| `cluster.settings.editors` | `set_cluster_settings`, `set_ingestor_settings`, `set_analyzer_settings`, `set_analyzer_overrides`, `set_processors`, `set_sampling`, `set_limits`, `set_clock_skew_settings`, `set_duplicate_settings`, `update_settings`, `redact_pii`, `add_blackhole`, `update_destination`, `delete_destination` |
| `cluster.settings.traffic_editors` | `update_receiver`, `receiver_action`, `destination_action`, `reload_instance` |

To give the rights to the basic-auth user `mcp`:

```yaml
role: main
shared_storage:
  type: s3
  s3: { bucket: otel-swissknife }
cluster:
  settings:
    editors: ["basic:admin", "basic:mcp"]
    traffic_editors: ["basic:mcp"]
```

The list changes with the rights: a client sees the change after 1 minute or less. `read_only: true` and `tools.deny` remove tools also when the user has the right. When the MCP server cannot read the role or the rights, it shows all tools. The proxy checks each call. Thus the list is only a help for the agent, and it is not the protection.

## Resources

The resource `otel-swissknife://api/openapi.json` is the full [OpenAPI schema](openapi.md) of the API (about 150 KiB of JSON). The MCP server gets it from the proxy at each read, thus it agrees with the version of the proxy. The resource is available also when `read_only: true`. To read one part only, use the tool `get_api_schema`.

The MCP server cannot do more than the API. For example, it cannot add a destination with a new address, because the API refuses it.

## Metrics

The MCP server shows Prometheus metrics on `/metrics`. The dashboard [`mcp/otel-swissknife-mcp.json`](../dashboards/mcp/otel-swissknife-mcp.json) shows them (see [Grafana dashboards](dashboards.md)).

| Metric | Labels | Function |
|---|---|---|
| `otel_swissknife_mcp_build_info` | `version` | Always 1. |
| `otel_swissknife_mcp_tool_calls_total` | `tool`, `result` | Tool calls. A read of the OpenAPI resource has `tool="resource:openapi"`. `result` is `ok`, `rejected` (the proxy answered 4xx), `proxy_err` (5xx) or `error` (no answer, or bad arguments). |
| `otel_swissknife_mcp_tool_call_duration_seconds` | `tool`, `result` | A histogram of the call durations (`_bucket`, `_sum` and `_count`). The bounds are 5 ms, 10 ms, 25 ms, 50 ms, 100 ms, 250 ms, 500 ms, 1 s, 2.5 s, 5 s, 10 s and 30 s. |
| `otel_swissknife_mcp_requests_total` | `method`, `protocol_version` | MCP requests, for example `tools/call` and `server/discover`. An unknown method or version is `other`. |
| `otel_swissknife_mcp_unauthorized_requests_total` | | Requests without valid credentials (401), with a token that does not have the necessary scopes or a role (403), or after too many wrong passwords (429). |

`metrics.groups.runtime: true` adds the metrics of the Go runtime and the process (`go_*`, `process_*`), as the `runtime` group of the [proxy](self-metrics.md).

By default, the metrics path has no authentication. Set `metrics.auth.tokens` to protect it. A scraper then sends `Authorization: Bearer <token>`. These tokens open only the metrics path, and the tokens of the MCP clients do not open it. `/healthz` stays open.

## Logs

The MCP server writes its logs to stderr. `logs.level` and `logs.format` (or `--log-level` and `--log-format`) set the level and the format. A tool call that fails has a line with the error. With the level `debug`, each tool call has a line with the tool, the duration and the size of the result. The logs do not contain arguments, results or tokens.

## Container and sidecar

The image is `ghcr.io/eenchev/otel-swissknife-mcp`. It listens on port 8090. Use it as a sidecar in the pod of the proxy:

- Set `listen: 0.0.0.0:8090` and `proxy.url: http://127.0.0.1:8080`. In a pod, the containers share `127.0.0.1`.
- Mount the tokens and the proxy password from a Secret, and refer to them with `${file:}`.
- Use `/healthz` for the probes.

The Helm chart has an option for the sidecar (`mcp.enabled`). See [MCP server sidecar](../charts/otel-swissknife/README.md#mcp-server-sidecar).

The release of the MCP server is part of the release of the proxy: the same tag `vX.Y.Z` publishes the image `ghcr.io/eenchev/otel-swissknife-mcp:X.Y.Z` and the archives `otel-swissknife-mcp-X.Y.Z-<os>-<arch>` (see [Releasing](RELEASING.md)). The first release is 0.0.2.
