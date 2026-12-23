## app

### What changed for you

- The config file has a new, more consistent format
  ([docs/configuration.md](docs/configuration.md)). The proxy refuses the old
  keys and names them in the error, so change your config file. The same names
  are in the API. The UI and the MCP server use them already.

  | Old | New |
  |---|---|
  | `disabled: true` | `enabled: false`, in all sections |
  | `runtime.role` | `role` |
  | `storage.instance_id` | `instance_id` |
  | `config` | `config_file` |
  | `capture.tail_size`, `capture.request_log_size` | `buffers.tail_items`, `buffers.requests` |
  | `self_metrics.groups` | `telemetry.metrics.groups` |
  | `telemetry.logs.otlp_disabled: true`, also in `telemetry.metrics` | `telemetry.logs.otlp.enabled: false` |
  | `opamp.listen`, `tokens`, `tls`, `max_agents`, `forget_after` | the same keys in `opamp.server` |
  | `opamp.client.enabled: true` | not necessary: `opamp.client.endpoint` turns on the client |
  | `max_request_mib: 16` | `max_request_size: 16MiB` |
  | `cors.max_age: 600` | `cors.max_age: 10m` |
  | `loadbalance` | `load_balance` |
  | `retry.initial`, `max`, `max_elapsed` | `retry.initial_interval`, `max_interval`, `max_elapsed_time`, as in the Collector |
  | `batch.enabled: true` | not necessary: a `batch` section is on |
  | `batch.max_bytes` | `batch.max_size` |
  | `contracts.registry` | `contracts.registries` |
  | `encryption_key`, `previous_encryption_keys`, `encryption_allow_plaintext` | `encryption.key`, `encryption.previous_keys`, `encryption.allow_plaintext` |
  | `leader_election` | `cluster.leader_election` |
  | `shared_storage.status_interval`, `settle_time`, `show_gone` | the same keys in `cluster` |
  | `shared_storage.command_poll`, `disable_commands: true` | `cluster.commands.poll_interval`, `cluster.commands.enabled: false` |
  | `shared_storage.settings_editors`, `traffic_editors`, `preflight_timeout`, `disable_settings: true` | `cluster.settings.editors`, `traffic_editors`, `preflight_timeout`, `enabled: false` |

- In the config of the MCP server, `metrics.disabled: true` is now
  `metrics.enabled: false`.
- A config from an OpAMP server sets the metric groups in
  `telemetry.metrics.groups`. The section `self_metrics` is gone.

### Fixed

- The error for a wrong key in the config file shows the line and the key, and
  no longer a type of the source code.

## chart

### What changed for you

- `config` has the new format of the app. The leader election settings of Main
  are now in `main.config.cluster.leader_election`.
- `mcp.metrics.disabled: true` is now `mcp.metrics.enabled: false`.
