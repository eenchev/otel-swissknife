# Edit, resend and compose

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 3b. Edit and resend (decided)

In the browser, you can select captured data, change it and send it to a backend. The proxy never changes the live flow. Each resend is a new, separate request.

Data that you can resend:
- One item, a selection, a full trace, a full capture, or an original **request**. An original request is byte-exact and has no changes. Use it to send the same batch again.

Edit procedures:
- **Form editor** for usual changes: set, rename or delete attributes (item, resource, scope). Change the span name, status, severity, body or metric value.
- **Raw editor**: The selection shows as OTLP JSON in a code editor with schema validation. The proxy sends the data exactly as the editor shows it.
- **Bulk transforms** for many items at the same time: set or delete an attribute, move timestamps to "now" (relative offsets do not change), make new trace and span IDs (parent links stay correct), replace `service.name`.

Send procedure:
- Target (decided): By default, the proxy sends to **exactly one backend**. You select it from the configured destinations, also when there are many. The proxy does not send copies to mirrors. For a load-balanced destination, you can select the destination (routing applies) or one specific endpoint. Ad-hoc endpoints are not available: the targets are only the destinations of the configuration file and black holes. To send to many or all destinations, you must select them explicitly. This is never the default.
- Options: repeat N times, rate limit, batch size, dry run. A dry run shows the request but does not send it.
- Optional mark header `x-otel-swissknife-resend: <id>` **[guess: on by default]**.

Tracking:
- Each resend becomes a request record with the origin `resend`. The record has links to the source items and to the edits. It shows the answer of the backend, as for live traffic.
- Loop guard: If the target is the proxy, or the mark header comes back, the proxy forwards the request but does not capture it again. Thus resends never fill captures with their own copies.
- The proxy never writes edits into the capture. The original data stays as captured. You can save edited versions as a new capture ("draft"). Then you can change them and send them again.

API: `POST /api/v1/resend` with `{source: {capture, items|trace_id|request_id}, edits: [...] | otlp_json, target: {destination, endpoint?} | {destinations: [...]} | {url, protocol, headers}, options}`. `GET /api/v1/resend/{id}` gives the status.

Safety: A resend can send data to production backends. Thus the dialog shows the target and the item count, and you must confirm. Resend is not available when the UI is open to the network without a token.

## 3c. Compose and send a custom signal (decided)

On the **Composer** screen, you make an OTLP request from the start, send it to a backend and see exactly what occurred. The Composer uses the same editor and send functions as edit and resend (3b).

Make the request:
- Select a signal and a template: span or small trace (N spans with parent links), gauge, sum (delta or cumulative), histogram, exponential histogram, summary, log record. Templates fill in correct default values (IDs, timestamps, a `service.name`).
- Edit with the **form editor** (resource, scope, items, attributes of all types, also arrays and maps) or with the **raw editor** (OTLP JSON with schema validation and autocomplete from the schema view). The two editors always show the same data.
- The proxy replaces placeholders when it sends: `{{now}}`, `{{now-5s}}`, `{{trace_id}}`, `{{span_id}}`, `{{uuid}}`, `{{seq}}`. Thus you can send a saved request many times with new IDs and timestamps.
- While you type, a line under the editor tells if the text is OTLP/JSON of the selected signal, and the number of resources and items. A green line is correct. A red line tells what is wrong, for example JSON that does not parse.
- Other start points: "open in composer" on a captured item or request, or import of an OTLP JSON or protobuf file.
- Saved requests: Each has a name. The proxy keeps them in `storage.dir`, or in a `composer` section of the configuration file when you save it there (6a). Thus they stay after a restart. You can export and import them as JSON.
- You can send incorrect data on purpose (the raw mode can skip validation). Use this to test how a backend handles bad input, for example missing IDs or incorrect types. The UI shows a warning but sends the data.

Send:
- Target: The rule is the same as for resend (3b). By default, there is one backend. Select it from the configured destinations (or one endpoint of a load-balanced destination). Ad-hoc endpoints are not available. Many targets are possible only when you select them explicitly.
- Route **direct** (default: only to the selected target) or **through the proxy**. Through the proxy, the request goes into the normal pipeline. The proxy counts it, captures it and sends it to all destinations, as for live traffic. The dialog tells you this.
- Repeat N times at a rate, with new placeholder values each time. Use this for small reproductions (at most 100 times). For more, use the [load generator](load-generator.md).

Troubleshooting view of each send (kept as a request record with the origin `composer`):
- The exact request: headers or gRPC metadata, encoded size, compression, decoded body.
- The exact answer: HTTP status or gRPC code, message and details (`RetryInfo`, `BadRequest`), `partial_success` counts and message, answer headers, and latency in parts (connect, TLS, first byte, total).
- Connection errors in plain words: DNS, connection refused, TLS handshake and certificate details, timeout.
- "copy as curl" and "copy as grpcurl". Use them to send the same request without the tool.

API: `POST /api/v1/compose/send` (`{request: otlp_json | template + edits, target, route, options}`), `GET/POST/DELETE /api/v1/compose/saved`.
