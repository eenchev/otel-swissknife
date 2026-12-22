## app

### What changed for you

- **Distributed setup: the pipeline metrics moved to Main.** Ingestors and analyzers now export only the metrics of their own health. Main exports the metrics of the telemetry that they handle (received requests, destinations, transforms, sampling, OTel Arrow, captures and the detected problems), with the label `instance_id`. Scrape Main, and change the alerts and the dashboards that read these metrics from the ingestors and the analyzers. See [Pipeline metrics on Main](docs/self-metrics.md#pipeline-metrics-on-main). Update all roles together: Main shows the metrics of an analyzer only after the update of that analyzer.
- Two self-metric groups are new because they were split: `received` (was in `core`) and `persistence` (was in `captures`). Both are on by default. If you turned `captures` off, turn `persistence` off too.
- The MCP server lists only the tools that work: no cluster tools on a standalone proxy, and on Main only the changes that its user has the right for. To get the tools that change the cluster, add the user of the MCP server (for example `basic:mcp`) to `shared_storage.settings_editors` and `traffic_editors`. See [Tools and rights](docs/mcp.md#tools-and-rights).
- The log lines of the distributed roles have `process_role` and `process_instance`, and their OTLP logs and metrics have `service.instance.id`.
- Import the Grafana dashboards again: the rows changed.

### New

- Three opt-in self-metric groups, each with its own dashboard row: `shared_storage` (requests, errors, duration and bytes of the shared storage), `control_plane` (periodic tasks, commands, preflight checks and publishes) and `api` (API requests by area). See [Self-metrics](docs/self-metrics.md#groups).
- The metrics path of all roles can have authentication (bearer tokens or basic auth), and the separate metrics listener can have HTTPS and mTLS. Off by default. See [Authentication of the metrics path](docs/self-metrics.md#authentication-of-the-metrics-path).
- MCP server: `logs.level` and `logs.format` (text or JSON), an opt-in `runtime` metric group, and `metrics.auth.tokens` for its metrics path. See [MCP server](docs/mcp.md#metrics).
- The log level `debug` shows each API request, periodic task and command.

### Fixed

- With `log-format json`, an error that stops the start and the errors of the own OTLP export are JSON too.

## chart

### New

- `serviceMonitor.authorization` and `serviceMonitor.basicAuth` for a metrics path with authentication.
- The probes of the ingestors and the analyzers follow `telemetry.metrics.prometheus.tls`, and the ServiceMonitor then uses HTTPS.
- `mcp.logs`, `mcp.metrics.groups` and `mcp.metrics.tokensSecret`.
