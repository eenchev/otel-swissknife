# Edit, resend and compose

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 3b. Edit and resend (decided)

From the browser you can take captured data, change it, and send it to a backend. The live flow is never modified; resends are new, separate requests.

What can be resent:
- a single item, a selection, a whole trace, an entire capture, or an original **request** (byte-exact, unchanged, for "send that exact batch again").

How to edit:
- **Form editor** for common changes: set / rename / delete attributes (item, resource, scope), change span name, status, severity, body, metric value.
- **Raw editor**: the selection as OTLP JSON in a code editor with schema validation; what you see is what is sent.
- **Bulk transforms** for many items at once: set/delete attribute, shift timestamps to "now" (keeping relative offsets), regenerate trace/span ids (keeping parent links consistent), override `service.name`.

How to send:
- Target (decided): by default **exactly one backend**, picked from the configured destinations, even when several exist; no fan-out to mirrors. For a load-balanced destination you can pick the destination (routing applies) or one specific endpoint. An ad-hoc endpoint (URL, protocol, headers) can be entered instead. Sending to several or all destinations is an explicit multi-select, never the default.
- Options: repeat N times, rate limit, batch size, dry run (show the request that would be sent).
- Optional marker header `x-otel-swissknife-resend: <id>` **[guess: on by default]**.

Tracking:
- Each resend becomes a request record with origin `resend`, linked to the source items and to the edits applied, and shows the backend's answer exactly like live traffic.
- Loop guard: if the target is the proxy itself (or the marker header comes back in), the request is forwarded but not re-captured, so replays never fill captures with their own copies.
- Edits are never written back into the capture; the original stays as captured. Edited versions can be saved as a new capture ("draft") to tweak and send again.

API: `POST /api/v1/resend` with `{source: {capture, items|trace_id|request_id}, edits: [...] | otlp_json, target: {destination, endpoint?} | {destinations: [...]} | {url, protocol, headers}, options}`; `GET /api/v1/resend/{id}` for status.

Safety: resend can hit production backends, so the dialog shows target and item count and asks for confirmation; it is disabled when the UI is exposed without a token.

## 3c. Compose and send a custom signal (decided)

A **Composer** screen lets you build an OTLP request from scratch, send it to a backend, and see exactly what happened. It shares the editor and send machinery with edit and resend (3b).

Building the request:
- Pick a signal and a template: span / small trace (N spans, parent links), gauge, sum (delta or cumulative), histogram, exponential histogram, summary, log record. Templates fill valid defaults (ids, timestamps, a `service.name`).
- Edit with the **form editor** (resource, scope, items, attributes of any type including arrays and maps) or the **raw editor** (OTLP JSON with schema validation and autocomplete from the schema view). The two stay in sync.
- Placeholders resolved at send time: `{{now}}`, `{{now-5s}}`, `{{trace_id}}`, `{{span_id}}`, `{{uuid}}`, `{{seq}}`, so a saved request can be sent many times with fresh ids and timestamps.
- Start points besides templates: "open in composer" on any captured item/request, or import an OTLP JSON or protobuf file.
- Saved requests: named, stored under `storage.dir` (or a `composer` section of the config file when saved there, 6a) so they survive restarts; export/import as JSON.
- Deliberately invalid data is allowed (raw mode can skip validation) to test how a backend handles bad input, e.g. missing ids or wrong types. The UI warns but sends.

Sending:
- Target: same rule as resend (3b): one backend by default, chosen from the configured destinations (or one endpoint of a load-balanced one), or an ad-hoc endpoint with protocol (gRPC, HTTP protobuf, HTTP JSON), compression, headers, TLS options and timeout set in the dialog. Several targets only by explicit multi-select.
- Route **direct** (default: only to the chosen target) or **through the proxy** (enters the normal pipeline, so it is counted, captured and fanned out to all destinations like live traffic; the dialog says so).
- Repeat N times, at a rate, with fresh placeholders each time, for small reproductions; not meant as a load generator.

Troubleshooting view of each send (stored as a request record with origin `composer`):
- the exact request: headers / gRPC metadata, encoded size, compression, the decoded body;
- the exact response: HTTP status or gRPC code, message and details (`RetryInfo`, `BadRequest`), `partial_success` counts and message, response headers, latency split into connect / TLS / first byte / total;
- connection errors in plain words (DNS, refused, TLS handshake and certificate details, timeout);
- "copy as curl" / "copy as grpcurl" so the same request can be reproduced outside the tool.

API: `POST /api/v1/compose/send` (`{request: otlp_json | template + edits, target, route, options}`), `GET/POST/DELETE /api/v1/compose/saved`.
