# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first, below `## Unreleased`. Every
section begins with `### What changed for you`; `### New` and `### Fixed`
follow when they have lines.

## Unreleased

### What changed for you

- MCP: choose the tools at the start with `tools.allow` and `tools.deny`
  (tool names or groups such as `read`, `write`, `destructive`, `capture`,
  `config`), the flags `--tools-allow` and `--tools-deny`, or the environment
  variables `OSK_MCP_TOOLS_ALLOW` and `OSK_MCP_TOOLS_DENY`. `--list-tools`
  shows the tools and their groups.
- Chart: `mcp.tools.allow` and `mcp.tools.deny` choose the tools of the MCP
  sidecar.
- Self-metrics are in groups (`core`, `runtime`, `destinations`,
  `destination_histograms`, `transforms` and more). Turn each group on or off
  in `self_metrics.groups`, in **Settings**, in the API
  (`/api/v1/self-metrics`) or with the MCP tools `get_self_metric_groups` and
  `set_self_metric_groups`. `destination_stats.export` still works, as the
  group `destination_histograms` (see [docs/self-metrics.md](docs/self-metrics.md)).
- The proxy dashboard has one row for each group.
- New self-metrics: Go runtime and process metrics, destination health,
  injected faults, transform and filter step counters. Rejected requests have
  a `reason` label (`decode`, `too_large`, `unauthenticated`).
- Requests that a receiver refuses for a bad or missing token are counted.
- Fixed: the OTLP/gRPC and Jaeger gRPC receivers did not check the receiver
  tokens.
- The MCP server's call duration is a histogram. Its dashboard shows p50 and
  p95 by tool.
- MCP: new tools for the Composer (`list_compose_templates`,
  `get_compose_template`, `compose_from_capture`, `list_compose_results`), the
  filter fields of a signal (`get_signal_meta`), one metric's cardinality
  (`get_cardinality_metric`), one run (`get_load`, `get_replay`), the live
  config (`get_live_config`), readiness (`get_readiness`), autosave
  (`set_config_autosave`) and resets (`reset_cardinality`, `reset_checks`,
  `reset_requests`). `update_destination` tells about the retry times and the
  load-balancing settings.
- A sidebar on the left has all pages and the views of the signal. Chips on
  the top bar select the signal.
- **Insights** has the analyses (checks, clock skew, duplicates, PII,
  cardinality, OTel Arrow, compare) as lenses, the ones that found something
  first, in place of seven tabs.
- The capture and item panels have one primary action and a "⋯" menu.
- The Agents page and the OTel Arrow lens show only when they are on.
- The Data flow card filters by a column and a value, and you can drag its
  boxes.
- A sender with no known agent shows its address; the load generator is
  "synthetic data (load generator)".
- Performance: the item list renders only the rows near the view, and
  "Load 200 older items" adds older pages. Send, Pipeline, Settings, Agents
  and the Collector page load their code on first open (first load 140 KB
  instead of 204 KB). A `bench` CI job runs the Go benchmarks (`make bench`).
- Fix: a shared link to an item lost the item when the page loaded again.
  The page now loads the item from the capture, also when it is not on the
  first page of the list.
- `#/send` opens the Send page.
- The destination table shows a black hole on one line, without a protocol.
- A receiver without tokens or mTLS on a non-loopback address logs a
  warning. The OTLP/HTTP receiver closes idle connections after 90 s.
- Destination form: the retry back-off times (first retry, longest wait,
  give up after) and the DNS re-resolve interval of load balancing.
- Receiver authentication: bearer `tokens` and `tls` (with mTLS) on the
  gRPC, HTTP and Arrow receivers, from the config file. The receiver card
  shows them in grey, or an "Unauthenticated" warning. CORS on OTLP/HTTP,
  editable in the UI, the API and the MCP tool `update_receiver`.
- The content uses the full width of the window. Send, Requests and Agents
  give the right column 42% of a wide screen.
- The name is "OTEL SwissKnife" in the README, the browser tab, the header,
  the API schema, the MCP server and the dashboards.
- Keyboard and contrast: focus rings, a skip link, keyboard rows in the item
  list, capture cards and Data flow boxes as buttons. The light theme text
  and accent are darker, for a contrast of 4.5:1 or more.
- Accessibility and keyboard review: the palette keeps the focus inside and
  gives it back when it closes. The "⋯" menus move with the arrow keys. The
  request rows and the trace spans open with Enter. All controls have a name,
  and each page has a title and a heading. The text of the primary buttons in
  the dark theme has a contrast of 4.5:1 or more. See
  [docs/accessibility.md](docs/accessibility.md).
- Shareable links: the URL keeps the capture, the search and the open item.
  "Copy link to this item" is in the "⋯" menu of the item.
- Command palette: ⌘K (Mac) or Ctrl+K (Linux, Windows) finds a page, a view,
  a lens or an action, and opens a pasted trace id.
- The Pause button is green while the pages refresh and red while they are
  paused.
- The demo bar is thinner, with soft stripes.
- The item detail looks like the span detail of the Grafana trace explorer,
  for all signals: chips with the service and the main fields, sections that
  you can close with a count, and striped key and value rows that align.
- The rules of a capture filter show as code, apart from its name.
- The Send editor formats the JSON of a template, a draft or a resend, so
  long lines are not cut.
- Pipeline, Agents and Settings are buttons on the top bar, next to Pause.
  The sidebar keeps the settings of one signal (Tail sampling for traces).
- The "any" and "all" options of the drop-downs start with a capital letter,
  and the signal cards say "last: just now".
- One **Pipeline** page: receivers → transforms → sampling → destinations,
  each with its state. Click a stage to edit it.
- One **Send** tool with three modes: send once, resend, load generator.
- Batching and fault injection of a destination are in an "Advanced"
  section. The receivers that are off are in a closed section.
- The cursor line of the charts is dotted, and shows at the same time on all
  charts of the page.
- Select items with checkboxes, then edit and resend them or export them as
  JSONL.
- Drag the handle next to the item detail to change its width.
- Denser table rows. Tabs show the selected tab raised in a track, and quiet
  buttons have the accent color, so both look clickable. "Loading" shows only
  after 300 ms, so a fast tab change does not flicker.
- The demo bar says DEMO in upper case, with stripes at both ends.

- Less text on the pages: the explanations are in a ⓘ button next to the
  card title, with a link to the doc. A lock icon marks a field from the config
  file. The paths of a receiver are in a closed Details section.
- One spacing scale, one corner radius and two text sizes for all pages.
  Empty states are one short sentence.
- In the demo, the message about writes links the README on GitHub.

- Phones and tablets: an open item or request covers the screen, with
  **← Back to the list**. The top bar wraps up to 900 px wide and scrolls away
  on a phone. The Insights lenses are one row that scrolls. On touch screens,
  the controls are at least 40 px high. No page scrolls sideways at 375 px.
- Chart: the README has a **Receiver authentication** section (tokens from a
  Secret, TLS from mounted files, CORS). The install notes warn when the OTLP
  receivers have no tokens and no mTLS, and show `https` for an HTTP receiver
  with TLS.

- Docs: the pages name the Insights lenses, the sidebar views and the Pipeline
  stages in place of the old tabs. The examples README lists receiver-auth.

### Fixed

- `PUT /api/v1/receivers/{kind}` (and the MCP tool `update_receiver`) without
  `listen` keeps the address. Before, it failed with "endpoints come from the
  config file".
- A bad item number in `GET /captures/{id}/items/{seq}` gives a clear message.
- "Load 200 older items" shows an error when the older page does not load.
- The arrow of a drop-down list is inside its border, with space around it.

## chart 0.0.5

### What changed for you

- The chart deploys otel-swissknife 0.0.5 and the MCP server 0.0.5. The
  values do not change, so you can upgrade without changes.

## app 0.0.5

### What changed for you

- The item detail has a **trace** view: the waterfall of the trace in the
  panel, with the span of the item selected. You do not go to a new page.
  Escape goes back to the fields.
- The capture filters are in a **Capture filters** card that shows the rules
  of each filter.
- The theme control is one icon button: auto, light, dark.
- The receiver cards on the Settings page have the same height, and their
  buttons are on one line.

## chart 0.0.4

### What changed for you

- The chart deploys otel-swissknife 0.0.4 and the MCP server 0.0.4. The
  values do not change, so you can upgrade without changes.
- The chart README links the live demo.

## app 0.0.4

### What changed for you

- The top bar has one menu button for all pages, in groups (Home, Signals,
  Tools, Configure), in place of a long row of tabs.
- The pipeline map is now the **Data flow** card of the Overview page, with
  the signal filter and the flow table. The Map page is gone: `#/map` opens
  the Overview page.
- The Lint page is gone: the editor of the Collector page checks the text
  while you type, also a config that you paste. `#/lint` opens the
  Collector page.
- The Settings page shows the receivers that are on as cards of the same
  size, and lists the others in one table with the setting to add.
- The top bar no longer shows the "OTLP troubleshooter" subtitle.

### New

- The MCP server 0.0.4: `send_otlp` accepts custom filter and transform
  steps for one send.
- Composer: send a request through custom filter and transform steps,
  for that send only. The live pipeline does not change. The result shows
  the counters of each step. The load generator and the MCP tool
  `send_otlp` accept the same steps.
- A public demo with synthetic data at <https://otel-swissknife.evgeni.dev>
  (see [docs/demo.md](docs/demo.md)).

## chart 0.0.3

### What changed for you

- The chart deploys otel-swissknife 0.0.3 and the MCP server 0.0.3.
  The new options below are off by default, so you can upgrade without changes.

### New

- `opamp.enabled` (off by default) starts the OpAMP server on
  `ports.opamp` and adds the `opamp` Service port (`service.opampPort`,
  4320).
- `arrow.enabled` opens the OTel Arrow receiver on port 4319 of the
  pod and of the Service (`ports.arrow`, `service.arrowPort`).
- `arrow.maxStreams` (default 32, `-1`: no limit) limits the open OTel
  Arrow streams.

## app 0.0.3

### What changed for you

- The receivers list has the new receiver `arrow`. It is off until you set
  `receivers.arrow.listen`.
- A destination with no `signals` list sends traces, metrics and logs. To
  send profiles, add `profiles` to its `signals`. A black hole takes all
  four signals.
- The default Kafka topics now also have `otlp_profiles`.

### New

- The MCP server 0.0.3 has the new tools `diff_captures`,
  `get_collector_config`, `preview_span_metrics`, `get_config_file_redacted`,
  `get_arrow_sizes`, `reset_arrow_sizes`, `get_profile_functions`,
  `get_capture_bundle`, `import_capture_bundle` and the OpAMP tools.
- Span-metrics preview: the new **Span metrics** tab of the traces page
  shows the RED metrics that the Collector `spanmetrics` connector makes
  from captured spans: one row per series with calls, errors, error rate,
  p50/p95/p99 from the buckets, the series count with a cardinality
  warning, and the connector YAML. API `POST /api/v1/traces/spanmetrics`,
  MCP tool `preview_span_metrics`. See [docs/span-metrics.md](docs/span-metrics.md)
  and `examples/span-metrics`.
- OTel Arrow receiver: `receivers.arrow.max_streams` (default 32, `-1`: no
  limit, flag `--arrow-max-streams`, chart `arrow.maxStreams`) limits the
  open streams. Each stream can use up to 70 MiB. A stream over the limit
  gets `RESOURCE_EXHAUSTED`. Metrics `otel_swissknife_arrow_streams` and
  `otel_swissknife_arrow_streams_refused_total`, a dashboard panel, a
  field in Settings, and `streams` in `GET /api/v1/arrow`.
- Capture diff: the new **Compare** tab of each signal page compares two
  captures, or two time windows (for example before and after a deploy).
  It shows the attribute keys (resource, scope, item), the names and the
  scopes that are missing in B or new in B, and the changes of distinct
  values per key and of series per metric. API `POST /api/v1/captures/diff`,
  MCP tool `diff_captures`. See [docs/capture-diff.md](docs/capture-diff.md)
  and `examples/capture-diff`.
- Collector config generator: the **Collector** tab, `GET
  /api/v1/collector-config` and the MCP tool `get_collector_config` turn the
  live settings into an OpenTelemetry Collector (contrib) config, with notes
  on what has no Collector equivalent and the lint findings. Secrets become
  `${env:...}` placeholders. See
  [docs/collector-config-generator.md](docs/collector-config-generator.md).
- Code editors: the Composer, Transforms, Lint, tail-sampling and Agents
  editors color the syntax (JSON, YAML, OTTL) and have a **Format** button
  (Shift+Alt+F). See [docs/code-editors.md](docs/code-editors.md).
- Config download: **Settings > Download (secrets redacted)** gives the
  config file as Save writes it, with the UI changes, and with each secret
  value replaced by `<redacted>` (`${env:}` and `${file:}` references
  stay). API `GET /api/v1/config/file/download`, MCP tool
  `get_config_file_redacted`. The Settings diff also hides the secrets.
- OpAMP: an optional OpAMP server (`opamp.listen` or `--opamp-listen`,
  usually port 4320, WebSocket and plain HTTP at `/v1/opamp`, optional
  bearer `tokens` and `tls`). The new **Agents** page lists the Collectors
  and SDKs that connect, with their health, attributes, components and
  effective config. For an agent that accepts it, **Apply** sends a remote
  config and **Restart** restarts it. API `/api/v1/opamp/agents`, MCP tools
  `list_opamp_agents`, `get_opamp_agent`, `set_opamp_remote_config` and
  `restart_opamp_agent`, metrics `otel_swissknife_opamp_agents` and
  `otel_swissknife_opamp_messages_total`, and the dashboard row OpAMP
  agents. See [OpAMP agents](docs/opamp.md) and `examples/opamp`.
- OTel Arrow: an optional OTel Arrow receiver (`receivers.arrow`, also takes
  plain OTLP/gRPC) and an optional Arrow destination (`type: arrow`). The
  OTel Arrow tab of each signal shows the Arrow bytes and the OTLP bytes of
  the same data side by side. API `GET` and `DELETE /api/v1/arrow`, MCP
  tools `get_arrow_sizes` and `reset_arrow_sizes`, metrics
  `otel_swissknife_arrow_batches_total` and
  `otel_swissknife_arrow_bytes_total`, and the dashboard row OTel Arrow.
  See [OTel Arrow](docs/arrow.md) and `examples/arrow`.
- The proxy receives, forwards and captures the development OTLP
  profiles signal, on gRPC and on OTLP/HTTP at `/v1development/profiles`.
  A new **Profiles** page has a **Functions** tab with the hot functions.
  Capture filters have `function`, `sample_type` and other profile fields.
  The API has `GET /api/v1/profiles/functions` and the MCP server has
  `get_profile_functions`. See [docs/profiles.md](docs/profiles.md).
- Capture bundles: **Export bundle** downloads one JSON file with the
  items of a capture, its filter, its counters and stats, with sensitive
  values masked (secret keys, e-mails, tokens, IP addresses and more).
  **Import bundle** shows the items of a bundle again as a new paused
  capture. API `GET /api/v1/captures/{id}/bundle` and
  `POST /api/v1/captures/import`, MCP tools `get_capture_bundle` and
  `import_capture_bundle`. See [Capture bundles](docs/bundles.md) and
  `examples/bundles`.
- The OTel Arrow tab also shows the OTLP bytes after zstd compression and
  the ratio to them. The Arrow library compresses its records with zstd, so
  this is the fair comparison. **Saved** now uses it. The metric
  `otel_swissknife_arrow_bytes_total` has the new encoding `otlp_zstd`.
- The flag `--arrow-listen` sets the listen address of the OTel Arrow
  receiver.

### Fixed

- `examples/load-test/start.sh` did not start a load: it read the
  template from the wrong place of the answer.
- On a screen narrower than 1400 px, the last tabs of the top bar
  (Agents, Settings) were hidden. The tabs now go to a second line.
- Without UI auth, each page load gave a 404 for `/auth/me` in the
  browser console. The answer is now 204 No Content.
- The buttons of the Collector tab were in a column; they are now in one
  row. A list with one difference says "1 difference".
- OTel Arrow from a real Collector: the receiver now accepts the gRPC
  compression names of the `otelarrow` exporter (`zstdarrow1` to
  `zstdarrow10`). Before, the exporter fell back to plain OTLP.
- The OpAMP supervisor example in the docs had the key
  `reports_remote_config`, which the supervisor 0.167.0 refuses. The new
  `examples/opamp/supervisor.yaml` is tested.
- UI: a signal tab follows the link and the back button. On a signal that
  does not have the tab (for example Tail sampling on Logs), the page shows
  Captured items, not an empty page.
- UI: a destination for all four signals shows "all".
- UI: the item list does not refresh while the pointer is on it, so a click
  opens the row that you see.
- UI: metrics and profiles do not show an error tile or an errors chart,
  because they have no error items. Long tile labels do not wrap.
- UI: Settings shows the OpAMP server. The OTLP/HTTP paths include
  `/v1development/profiles`. The component health of an agent with many
  components starts closed, errors first, and the effective config scrolls.
- Security: a bad OTel Arrow batch could make the Arrow library panic and
  stop the proxy. The receiver now answers `INVALID_ARGUMENT`. A panic in
  any gRPC request, Jaeger UDP datagram or Kafka message is now logged and
  does not stop the proxy. See [security](docs/security.md#bad-requests).
- Security: a small gRPC message with zstd compression could ask for a
  512 MiB window. The window is now at most 8 MiB.
- Security: the OpAMP server had no header timeout (slow clients could
  keep many connections open). It now has a 10 s header timeout, a 64 KiB
  header limit and a 90 s idle timeout. Each agent now keeps at most 1 MiB
  of effective config and 1000 component health entries, and an instance
  uid must have 1 to 32 bytes. Without `opamp.tokens` on an address that
  is not loopback, the proxy logs a warning.
- Security: a capture bundle showed the value of a filter rule on a secret
  attribute (for example `attributes.db.password`). The bundle now masks it.
- Security: the import of a bundle with more than 1,000,000 small items
  decoded all items before the check. The proxy now checks the count first.
- Security: the Arrow library could allocate many GiB for a small,
  crafted Arrow batch. The proxy now checks the metadata of each Arrow
  message before the library reads it, and refuses the batch with
  `INVALID_ARGUMENT`.

## chart 0.0.2

### What changed for you

- The proxy and the MCP server images default to the `appVersion` tag
  of the chart, never `latest`. CI checks this.
- The chart always runs one replica, because otel-swissknife is a tool
  for troubleshooting, not a distributed component. `replicaCount` is removed.
  If you set it, the chart stops with an error.
- `values.schema.json` checks all values. An unknown value or a wrong
  type stops the install with an error.

### New

- The chart deploys otel-swissknife 0.0.2 and, with `mcp.enabled`, the MCP
  server 0.0.2 as a sidecar.
- `mcp.enabled` adds the MCP server as a sidecar, with the `mcp`
  Service port (8090), bearer tokens from a Secret, optional basic auth and
  TLS to the proxy, HTTPS for the MCP clients and ServiceMonitor metrics.
- With `ui.tls` in `config`, the UI probes use HTTPS, or TCP when the
  clients need a certificate. `serviceMonitor.tlsConfig` is new.
- Artifact Hub shows the changelog of each new chart version.
- The logo of the project as the chart icon on Artifact Hub.
- `mountFiles` mounts files from a Secret or a ConfigMap that exists,
  as a directory or as one file (`subPath`). `inlineFiles` writes files from
  the values (or from `--set-file`) to a Secret and mounts them. `env` sets
  plain environment variables. The chart README tells how to give
  credentials as environment variables or files.
- Artifact Hub metadata, so that Artifact Hub shows the chart as from a
  verified publisher.
- Separate `startupProbe` (`/livez`), `livenessProbe` (`/livez`) and
  `readinessProbe` (`/readyz`), each configurable or removable with `null`.

## app 0.0.2

### What changed for you

- UI, Destinations: the row buttons are smaller and wrap, so the table fits
  without a scroll bar. A destination for all three signals shows "all". The
  Overview shows the Kafka receiver as "consuming".
- UI: the logo is in the header. All seven stat tiles of a signal fit in one
  row. The fields that come only from the config file look disabled. The
  Composer editor does not wrap long lines. A long attribute list in the item
  table is cut, and the full text shows when you point at it.
- New logo: the grey line on the left is removed. The orange tools, the handle
  and the arrow stay. It is the README image, the tab icon and the chart icon.
- The proxy no longer answers `/healthz`. Use `/livez` for liveness probes
  (the chart already does). The MCP server keeps `/healthz`.
- A path that is not a UI file or an API route now answers 404. Before, it
  answered the UI page with 200, thus a probe on a wrong path did not fail.
- `GET /api/v1/captures/{id}/traces/{traceId}` is removed. Use
  `GET /api/v1/traces/{traceId}`: it finds the trace in the live tails and in
  all captures.
- The container image now uses the distroless Debian 13 base image
  (`gcr.io/distroless/static-debian13:nonroot`). The user stays UID 65532.
- The UI and the API refuse a browser request from another web page that
  changes data (403). When the UI listens on a loopback address, a `Host`
  header that is not `localhost` or a loopback address gets 403. Use
  `localhost` or `127.0.0.1` in the address. See
  [docs/security.md](docs/security.md).
- A destination endpoint with a user name or password in the URL is an
  error. Put credentials in `headers`.
- Without `--config`, Save to file writes only a new `.yaml` or `.yml` file.
- More request headers show as `<redacted>`: all names that contain `token`,
  `secret`, `key`, `auth`, `password`, `session`, `credential` or `signature`.

### New

- Optional `zstd` and `snappy` compression for each destination, next to
  `gzip` (default `none`). The receivers also accept zstd and snappy.
- Optional batching for each destination (`batch`, off by default, editable
  in the UI, default timeout 500ms). Each request, captured item and trace span shows the answer of
  each backend for its batch. See [Compression and batching](docs/batching.md).
- MCP server: the resource `otel-swissknife://api/openapi.json` gives the
  OpenAPI schema of the proxy API. The tool `get_api_schema` gives an index of
  it, the operations of one path, or one schema. See [docs/mcp.md](docs/mcp.md).
- OpenAPI schema: `GET /api/v1/openapi.json` gives an OpenAPI 3.1 document of
  the REST API, with a schema for each request and answer. The proxy makes it
  from its routes and Go types. `api/openapi.json` is in the repository, and
  CI fails when it is not up to date. See [docs/openapi.md](docs/openapi.md).
- Pipeline map: the new Map page shows a live graph of the data flows, from
  the services (`service.name`, `service.namespace`, SDK language), through
  the senders (user agent and peer host, for example a Collector), to the
  receivers and the destinations, with a table of the flows and their rates.
  New self-metric `otel_swissknife_active_services` and a dashboard row. MCP
  tools `get_pipeline_map` and `reset_pipeline_map`. See
  [docs/pipeline-map.md](docs/pipeline-map.md).
- Duplicate detector: the Duplicates tab of each signal page shows the
  services that send the same spans (trace and span ID), log records or data
  points (same content and resource) more than one time in a window, and if
  the duplicates were in one request or in later requests. Set `duplicates`
  in the config or in the tab. New self-metric
  `otel_swissknife_duplicate_items_total` and a dashboard row. MCP tools
  `get_duplicates`, `set_duplicate_settings` and `reset_duplicates`. See
  [docs/duplicates.md](docs/duplicates.md).
- PII scanner: the PII tab of each signal page shows the keys whose values
  look like personal data or secrets (e-mail, card number, US SSN, IBAN, JWT,
  bearer token, API key, IP address, secret keys), with a masked example and
  the services. Click Redact to add a transform step that replaces them with
  `***`. New self-metric `otel_swissknife_pii_findings_total` and a dashboard
  row. MCP tools `get_pii_findings`, `redact_pii` and `reset_pii`. See
  [docs/pii.md](docs/pii.md).
- Clock-skew detector: the Clock skew tab of each signal page shows the
  services that send items with a time in the future (ahead) or much older
  than their arrival (late), with the offsets. Set the thresholds in
  `clock_skew` or in the tab. New self-metric
  `otel_swissknife_clock_skew_items_total` and a dashboard row. MCP tools
  `get_clock_skew`, `set_clock_skew_settings` and `reset_clock_skew`. See
  [docs/clock-skew.md](docs/clock-skew.md).
- Sampling of the forwarded traces: opt-in head sampling (a percentage of
  traces, by trace ID) and tail sampling (Collector `tail_sampling` policies,
  after `decision_wait`). Set it in the `sampling` section or in Traces >
  Tail sampling. New self-metrics and a Sampling dashboard row. The MCP server
  has the tools `get_sampling` and `set_sampling`. See
  [docs/sampling.md](docs/sampling.md).
- Tail-sampling simulator: the Traces page has a Tail sampling tab. Paste
  the policies of a Collector `tail_sampling` processor, and see which
  captured traces the Collector would keep, and the decision of each policy.
  The MCP server has the tool `simulate_tail_sampling`. See
  [docs/tail-sampling.md](docs/tail-sampling.md).
- Backend limits: set the limits of your backend in the `limits` section or
  in the Checks tab. The proxy shows requests that are too large, attribute
  names and values that are too long, too many attributes or labels, and log
  bodies that are too large, before the backend rejects them. The new
  self-metric `otel_swissknife_limit_violations_total` counts them. The MCP
  server has the tools `get_limits` and `set_limits`. See
  [docs/limits.md](docs/limits.md).
- The MCP server is released with the proxy, with the same version: the image
  `ghcr.io/eenchev/otel-swissknife-mcp` and the archives
  `otel-swissknife-mcp-<version>-<os>-<arch>`.
- Built with Go 1.27. All Go modules, UI packages and GitHub Actions are at
  their latest versions.
- `/livez` and `/readyz` health endpoints on the UI port. `/readyz` answers
  503 until every enabled OTLP receiver listens, and while shutting down.
  `/healthz` stays as an alias of `/livez`.

### Fixed

- The OTLP/HTTP receiver and the Zipkin, Jaeger and remote write receivers
  answer a method that is not POST with 405 and an `Allow: POST` header. Before,
  a GET to `/v1/traces` got 415 (unsupported content type).
- A capture cannot take the id of the live tail of a different signal (for
  example `tail-logs` for traces). Before, such a capture hid that live tail.
- The `test_destination` MCP tool does not ask for an `action` argument.
- Security: the OIDC sign-in state cookie could be used as a session
  cookie, thus a person without an account could get past the OIDC sign-in.
  The cookie signature now covers the cookie name.
- Security: the UI and the API had no protection against cross-site requests
  (CSRF) and DNS rebinding, and no Content-Security-Policy. The MCP server
  had no cross-origin protection.
- Shutdown: a load-generator run, a replay or a Composer send that was in
  progress at shutdown could crash the proxy.

## chart 0.0.1

### What changed for you

Nothing; this is the first release of the chart.

### New

- Helm chart `oci://ghcr.io/eenchev/charts/otel-swissknife`, deploying
  otel-swissknife 0.0.1: one Service for OTLP gRPC (4317), OTLP HTTP (4318)
  and the UI (8080), the application config from `config` or
  `existingConfigMap`, optional `ingress` for the UI, `serviceMonitor` for
  `/metrics` and `persistence` for captures, `/healthz` probes and a
  non-root, read-only pod.

## app 0.0.1

### What changed for you

Nothing; this is the first release.

### New

- OTLP proxy for traces, metrics and logs over gRPC and HTTP (protobuf and
  JSON), forwarding the original bytes to a primary backend and mirrors, with
  load balancing; the client gets the primary's real answer. With no
  destinations it acts as a black hole.
- Web UI (Preact) with a debug screen per signal: live throughput and the
  outcome of every request.
- Captures with filters by type and attributes and sampling, browsable in the
  UI, optionally kept on disk (`--data-dir`).
- Edit and resend captured data, or compose custom OTLP and send it to a
  backend.
- Config autosave from the UI, Prometheus `/metrics` and `/healthz`.
- Container image `ghcr.io/eenchev/otel-swissknife:0.0.1` for linux/amd64 and
  linux/arm64, signed with cosign, and binaries for Linux, macOS (amd64,
  arm64) and Windows (amd64).
