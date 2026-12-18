# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first, below `## Unreleased`.

## Unreleased

## chart 0.1.1

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.1 and the MCP server 0.1.1. The
  values do not change, so you can upgrade without changes.

## app 0.1.1

### What changed for you

- Nothing; you can upgrade without changes.

### Fixed

- On a narrow screen, **← Back to the list** is a thin row at the top of
  an open agent, item or request. It uses less space, and it stays on top
  while the detail scrolls.
- The demo bar stays visible when an agent, item or request is open on a
  narrow screen.

## chart 0.1.0

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.0 and the MCP server 0.1.0. The
  values do not change, so you can upgrade without changes.

## app 0.1.0

### What changed for you

- The proxy lints an OpAMP remote config before it sends it to an agent.
  A config with lint errors gets HTTP 422 with the errors, and the proxy
  does not send it. In the UI, **Apply** is off while the config has lint
  errors. Warnings do not stop the send. This applies to the UI, the API
  and the MCP tool `set_opamp_remote_config` ([docs/opamp.md](docs/opamp.md)).
- Env refs in an OpAMP remote config (`${env:VAR}`, `${VAR}`,
  `${VAR:-default}`) are for the remote Collector. The proxy sends them as
  they are: it does not expand them from its own environment, and the lint
  does not check if they are set.

### Added

- The demo shows the Kafka receiver and the **Agents** (OpAMP) page. A new
  demo feed (`cmd/demofeed`) runs a Kafka broker with made-up messages and
  fake OpAMP agents while CI records the demo (docs/demo.md).

### Fixed

- The item list does not flicker or move when you pick a From or To time.
  The list loads only the last time that you pick, it ignores late answers
  to an older search, and it keeps its height when fewer items match.
- The payload size percentiles of a destination show whole bytes
  (`950 B`). Before, a small size showed all its decimals.
- The links in a sentence (the banners and the small hints) are
  underlined, so you can see them without their colour.
- **Agents**: **Restart** is in the header of the agent detail, next to
  the health pill. The column "Can take" is now **Capabilities**. Its pills
  stay on one line when there is room, and the `config` pill has enough
  contrast.
- The `primary` and `faults` badges of a destination do not overlap in a
  narrow Name column.

## chart 0.0.10

### What changed for you

- The chart deploys OTEL SwissKnife 0.0.10 and the MCP server 0.0.10. The
  values do not change, so you can upgrade without changes.

## app 0.0.10

### What changed for you

- Nothing; you can upgrade without changes. This release has UI and OpAMP
  fixes only.

### Fixed

- A dropdown near the bottom of the window opens its list above it. Before,
  the list was off screen (for example the backend answer filter of the
  item lists).
- The agent details on the **Agents** page open on phones and tablets.
  Before, a click on an agent did nothing on a screen of 1000 px or less.
- **Connected** of a plain HTTP OpAMP agent is the start of its
  connection. Before, it changed on each poll.
- **Agents**: an agent that does not report its health has a grey
  `no health data` pill, not an orange one. **Apply** and **Restart** are
  off while the agent is offline. **Restart** tells when it sent the
  command. A remote config that fails shows the error in a red box.
- **OTel Arrow**: when Arrow is larger than OTLP zstd, **Saved** shows
  `N% more` in orange and a note tells why. The second column is **Name**.
- On phones, the agent and Arrow tables show only their main columns.
- The **Details** of the Kafka consumer are below all its fields.

## chart 0.0.9

### What changed for you

- The chart deploys OTEL SwissKnife 0.0.9 and the MCP server 0.0.9. The
  values do not change, so you can upgrade without changes.

## app 0.0.9

### What changed for you

- Security: a value that you type in the UI, the API or the MCP server can
  no longer read an environment variable or a file after a save and a
  reload. Save writes `${` in such a value as `$${`. Before, for example a
  black hole named `${file:/etc/passwd}` got the content of the file after
  a reload. Only the text of the config file can have `${env:...}` and
  `${file:...}` references ([docs/security.md](docs/security.md)).
- The item list of each signal has **From** and **To** time fields. They
  show only the items that the proxy received in that time window. The
  API (`GET /api/v1/captures/{id}/items?from=…&to=…`) and the MCP tool
  `get_capture_items` have the same filter.
- The **Span metrics** view of traces has its own chart: the span duration
  (p50, p95, p99) of each second. It does not show the spans of the
  **Insights** chart again.
- The **Flame graph** view of profiles has its own chart: the samples per
  second, with the samples per profile.
- `GET /api/v1/stats/{signal}` and the MCP tool `get_signal_stats` have the
  new values: `duration_p*_ms` and `samples` on each history point, and
  `span_duration` for the window.
- The dropdowns of the UI are styled menus, in the theme of the UI, in
  place of the menus of the browser. The arrow keys, Home, End, Enter and
  Esc operate them ([docs/accessibility.md](docs/accessibility.md)).
- The ⓘ help popup has a **Docs** bar at the bottom that opens its doc.
- The corner actions of the panels are grey icon and label buttons.
- Small UI fixes: bold labels on the stat tiles, a grey line under the
  sidebar section titles, a steady filter bar in **Data flow**, an aligned
  **Span metrics** form, aligned Overview signal cards on narrow screens,
  and a zoom hint and a narrow **Both** layout in the flame graph.
- The demo shows the flame graph of each profile in the item detail, and
  its traffic comes in waves.
- The fields of a profile in the item detail show the sample type and the
  period type in short (`cpu/nanoseconds`). The raw list of top functions
  is gone from the fields: the **Flame graph** view shows them.
- Accessibility: all headings below the page `h1` are `h2`, so the levels
  do not skip. Wide tables and the Data flow map that scroll on a phone get
  the keyboard focus. The boxes of the Data flow map have their full text
  as their name. axe-core finds no problems on any page
  ([docs/accessibility.md](docs/accessibility.md)).

## chart 0.0.8

### What changed for you

- The chart deploys OTEL SwissKnife 0.0.8 and the MCP server 0.0.8. The
  values do not change, so you can upgrade without changes.
- The chart icon on Artifact Hub is the new logo.

## app 0.0.8

### What changed for you

You can upgrade without changes to the config. The changes are:

- A new logo: a pocket knife with a blade, a screwdriver and an awl open
  from one end. It is in the browser tab, the UI header, the README and
  the Helm chart icon.
- The Profiles page has a **Flame graph** view, as in the Grafana profiles
  explorer: a top functions table, a flame graph, both side by side, and a
  sandwich view of the callers and callees of one function. Click a frame
  to zoom, and search to highlight functions. The item detail of a profile
  has a **Flame graph** view of only that profile. The view replaces the
  **Functions** view.
- The API has `GET /api/v1/profiles/flame` and the MCP server has
  `get_profile_flame`. See [docs/profiles.md](docs/profiles.md).
- `otlpgen -signals profiles` sends deeper, more real stacks.
- The flame graph is faster on large profiles, keeps the numbers of the
  table on screen on a phone, and shows the top function in the Sandwich
  view when no function is chosen.
- The rate chart of a signal page fits the view below it: items, errors
  and drops for Items, requests and rejects for Requests, bytes for
  Breakdown, and profiles for the Flame graph. See
  [docs/rate-chart.md](docs/rate-chart.md).
- **Overview** is the first top tab, before the signals. The tab of the
  selected signal has the accent color and a line under it.
- The Send page sends the signal of the sidebar. The signal dropdown is
  gone, and the URL names the signal (`#/composer?signal=logs`). Only the
  templates, drafts and custom steps of that signal show. The OTLP/JSON
  editor has a **Copy** button next to **Format**.
- The Collector config page has **Regenerate** and **Copy**. **Download**
  is gone. The notes are one comment block at the top of the YAML.
- The Overview and the Destinations card of the Pipeline page have a
  **primary** / **async** switch for the response mode. Its help opens
  from the ⓘ button.
- The Data flow card centers the boxes of each column. Its first filter
  shows **Role** until you select Service, Sender, Receiver or SDK.
- The **Tail sampling** checkbox has a label above it, as the other fields.
- The item list shows the "paused" hint after the **auto-refresh**
  checkbox, so the checkbox does not move.
- If **Reset counters** fails, the rate chart shows the error under its
  title. In the demo, it shows the demo message.
- **Esc** closes only the command palette, not also the open item below it.
- The demo bar shows ⌘K on macOS and Ctrl+K on other systems, and no key
  hint on touch screens.

### Fixed

- Phones: in the Data flow map, a swipe scrolls the page, and a long
  press on a box starts to move it. The Pipeline stages show in two
  columns with no arrows. The last tile of an odd count fills its row.
  The help of each self-metric group shows below its name. The demo bar
  shows a short text, so it is not cut.
- A sparkline keeps room above its line, so a steady rate shows as a
  line, not as a filled bar.
- On a phone or a tablet, a tap outside the open sidebar closes it.
- Security: the flame graph stops a stack at 1024 frames. The frames of
  a deeper stack end in one `(truncated)` frame. Before, one sample with
  a very deep stack could stop the proxy or the browser.
- `GET /api/v1/profiles/flame?seq=` of an item that is not in the buffer
  answers 404 with `item not in buffer (evicted?)`.
- The axis of a rate chart shows `2.5`, not `2.50`. A latency under
  0.1 ms shows as `< 0.1 ms`, not `0.0 ms`. The items per request of a
  destination are whole numbers. The Breakdown peak shows its unit (`/s`).

## chart 0.0.7

### What changed for you

- The chart deploys OTEL SwissKnife 0.0.7 and the MCP server 0.0.7. The
  values do not change, so you can upgrade without changes.

## app 0.0.7

### What changed for you

You can upgrade without changes to the config. The UI changes are:

- The Send page has one editor and one **Send** button, with no mode tabs.
  The load generator opens from a button next to **Send**. A resend starts
  from **Edit & resend** on an item.
- A destination row has **Edit** and a **⋯** menu for the other actions, so
  the row does not wrap. The last error shows when you move the pointer on
  the health badge.
- The Overview does not show the receivers that are off.
- The section headings of the sidebar are bold.
- The number tiles of a signal page fill the row, so long values such as
  `11.9 KiB/s` show in full.
- On a phone, the rate chart is taller and its text is larger, the pipeline
  map keeps a readable size and scrolls to the side, and the capture filter
  cards use the full width.
- The items toolbar keeps **errors only** on the same line as the search.

### New

- The demo has profiles: CPU profiles of the `checkout` and `payment`
  services.
- Each signal page has one [rate chart](docs/rate-chart.md): items, errors
  and drops per second on one scale, marks for config reloads, faults and
  destinations down or up, and the key numbers (rate now, peak, p95 send
  latency, error %). `GET /api/v1/stats/{signal}` and the MCP tool
  `get_signal_stats` have the same data.
- The rate chart shows **failed %** for every signal: the failed share of
  all sends, which is never over 100%, and a line for each destination when
  there are two or more. `GET /api/v1/stats/{signal}` has a new
  `destinations` list, and the Grafana dashboard has a **Failed items %**
  panel.
- The trace view has a service map of the trace: a box for each service with
  its span and error counts, and an arrow for each call between services.
- The item detail has a **Logs (n)** tab next to **Trace (n)**. The two tabs
  show their counts before you click them.
- The OTTL editors of the Transforms and the Composer steps color paths
  (`span.name`) and enums (`SEVERITY_NUMBER_INFO`).
- The OTTL check gives yellow warnings: a filter condition `true` (it drops
  every item), and a line that repeats an earlier line.

### Fixed

- The items toolbar of metrics and profiles has no **errors only** box:
  these signals have no error items.
- The Overview fits a phone screen.
- On a phone, the Insights tab and the pages with wide tables were wider
  than the screen.
- The Pipeline page showed destinations that sent nothing yet (idle) as
  failing.
- **Send** and **Start load** are off until you choose a destination for a
  direct send. Before, they asked to send to "no destination" and failed.
- In the trace waterfall, a log record after the end of the trace put its
  mark on the duration text. The mark now stays at the end of the track.
- Log records in the trace view have the color of their severity: grey for
  info, yellow for warnings, red for errors. Before, info was yellow.
- When the OTTL check cannot run, for example in the recorded demo, a note
  under the editor tells why. Before, the editor showed no underlines and no
  reason.

## chart 0.0.6

### What changed for you

- The chart deploys OTEL SwissKnife 0.0.6 and the MCP server 0.0.6. The
  values do not change, so you can upgrade without changes.

### New

- `mcp.tools.allow` and `mcp.tools.deny` choose the tools of the MCP
  sidecar.
- The README has a **Receiver authentication** section (tokens from a
  Secret, TLS from mounted files, CORS). The install notes warn when the OTLP
  receivers have no tokens and no mTLS, and show `https` for an HTTP receiver
  with TLS.

## app 0.0.6

### What changed for you

- The name is "OTEL SwissKnife" in the UI, the README, the API schema, the
  MCP server and the dashboards.
- The UI has a new layout: a sidebar with the pages and the views of the
  signal, signal chips on the top bar, and Pipeline, Agents and Settings
  next to Pause. The analyses are lenses in **Insights**. One **Pipeline**
  page has the receivers, transforms, sampling and destinations. One **Send**
  page sends once, resends and runs the load generator. Old links still open
  the right view.
- Self-metrics are in groups (`core`, `runtime`, `destinations`,
  `destination_histograms`, `transforms` and more). `destination_stats.export`
  still works, as the group `destination_histograms`. Rejected requests have
  a `reason` label. The proxy dashboard has one row for each group. See
  [docs/self-metrics.md](docs/self-metrics.md).
- The MCP call duration is a histogram. Its dashboard shows p50 and p95 by
  tool.
- A receiver without tokens or mTLS on a non-loopback address logs a
  warning at start.

### New

- Receiver authentication: bearer `tokens` and `tls` (with mTLS) on the
  gRPC, HTTP and Arrow receivers, from the config file. The receiver card
  shows the state, or an "Unauthenticated" warning. CORS on OTLP/HTTP, which
  you can change in the UI, the API and the MCP tool `update_receiver`. See
  [docs/receiver-auth.md](docs/receiver-auth.md).
- MCP: choose the tools at the start with `tools.allow` and `tools.deny`
  (names or groups such as `read`, `write`, `destructive`, `capture`), the
  flags `--tools-allow` and `--tools-deny`, or `OSK_MCP_TOOLS_ALLOW` and
  `OSK_MCP_TOOLS_DENY`. `--list-tools` shows the tools and their groups.
- MCP: new tools for the Composer, the filter fields of a signal, one
  metric's cardinality, one load or replay run, the live config, readiness,
  autosave, resets, and the self-metric groups.
- New self-metrics: Go runtime and process, destination health, injected
  faults, transform and filter steps, and requests refused for a bad token.
- Command palette: ⌘K (Mac) or Ctrl+K (Linux, Windows) finds a page, a view,
  a lens or an action, and opens a pasted trace id.
- Shareable links: the URL keeps the capture, the search and the open item.
  "Copy link to this item" is in the "⋯" menu of the item.
- Item list: select items to resend or export them as JSONL, drag the width
  of the detail, and "Load 200 older items". A long list renders only the
  rows near the view. The item detail has chips and sections with counts.
- Destination form: the retry back-off times and the DNS re-resolve interval
  of load balancing.
- Phones and tablets: an open item or request covers the screen, the top
  bar wraps, and touch targets are at least 40 px high.
- Accessibility: keyboard use of all pages, focus rings, a skip link, and a
  contrast of 4.5:1 or more in both themes. See
  [docs/accessibility.md](docs/accessibility.md).
- Wide screens use the full width of the window.
- Pages that you do not open do not load their code: the first load is
  140 KB instead of 204 KB. A `bench` CI job runs the Go benchmarks.

### Fixed

- The OTLP/gRPC and Jaeger gRPC receivers did not check the receiver tokens.
- A shared link to an item lost the item when the page loaded again.
- `PUT /api/v1/receivers/{kind}` without `listen` failed with "endpoints come
  from the config file". It now keeps the address.
- A bad item number in `GET /captures/{id}/items/{seq}` gives a clear
  message.
- The arrow of a drop-down list is inside its border.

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
