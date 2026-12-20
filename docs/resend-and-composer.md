# Edit, resend and compose

The **Composer** (the **Send a sample** page) makes an OTLP request, sends it to a backend and shows exactly what occurred. To resend captured data, open an item on the **Traces**, **Metrics**, **Logs** or **Profiles** page and click **Edit & resend**. The Composer then shows the item. The proxy never changes the captured data or the live flow. Each send is a new, separate request.

## Start points

- **Compose**: The **Send a sample** page is in the ⚙ menu. It sends the signal of the last signal page (for example, open **Logs**, then **Send a sample**, to send logs). The URL names the signal: `#/composer?signal=logs`. Select a template of that signal: `span` or `trace` (spans with parent links), `gauge`, `sum`, `histogram`, `exponential_histogram`, `summary`, `log`. Drafts show only for their signal. Templates fill in correct values (IDs, timestamps, a `service.name`).
- **Start from** in **Send › Compose**: select a capture. The editor gets the newest 1000 items of the capture as one request.
- **Edit & resend** on an item: the item, with its resource and scope. **Edit & resend whole trace**: the captured spans of its trace. **Edit & resend all** on a capture: its items (a maximum of 1000). The proxy reads the items as soon as you select them, thus the live tail cannot drop them before you send.

## Edit

- The editor shows the request as OTLP/JSON, with hex trace and span IDs. The editor colors the JSON. **Format** (or **Shift+Alt+F**) formats the text; see [Code editors](code-editors.md). **Copy** copies the text to the clipboard. **Save draft** keeps the text in the browser.
- While you type, a line under the editor tells if the text is OTLP/JSON of the signal, and the number of resources and items. A green line is correct. A red line tells what is wrong, for example JSON that does not parse.
- The proxy replaces placeholders for each send:
  - `{{now}}`, `{{now-5s}}`: the time in Unix nanoseconds.
  - `{{trace_id}}`: a new trace ID, the same everywhere in the request. `{{trace_id:b}}`: another trace ID, the same for each `b`.
  - `{{span_id}}`: a new span ID each time. `{{span_id:root}}`: a span ID, the same for each `root` (for parent links).
  - `{{seq}}`: the number of the send when you repeat, from 1.
- Options for the full request:
  - **shift timestamps to now**: moves all timestamps, thus the newest one is now. The offsets between the items do not change.
  - **new trace/span ids**: replaces the IDs. The parent links and the links from logs to spans stay correct.
  - **service.name**: sets `service.name` on each resource.
- You can send incorrect data on purpose, for example to test how a backend handles bad input.

## Custom steps

You can send a request through a custom pipeline of filters and transforms. The custom steps are for one send only. The live steps of the pipeline do not change. See [transforms and filters](transforms-and-filters.md) for the OTTL syntax.

1. In the **Custom steps for this send** card, click **+ Filter** or **+ Transform**. To start from the live pipeline, click **Copy the live steps**.
2. Write the conditions or the statements. The editor shows OTTL errors while you type.
3. Set the route to `direct` and select a target. Click **Send**.

The proxy runs the steps on the request after the edits and before the send. Thus the body in the result is the request after the steps. Each step is for the signal of the page: the step shows the signal, but you cannot change it. **Copy the live steps** copies only the live steps of this signal. Profiles have no OTTL steps.

- If the steps drop all items, the proxy sends nothing. The attempt has the state `dropped`.
- The route `through the proxy` does not accept custom steps. That route uses the live steps.
- The [load generator](load-generator.md) runs the same custom steps on each request.

The result of the send shows the item count before and after the steps, and the counters of each step: items, dropped items and errors.

## Send

- **Target**: one configured destination or black hole. Ad-hoc endpoints are not available. See [config reload and endpoint lock](config-reload.md).
- **Route**: `direct` (default) sends only to the target. `through the proxy` puts the request into the normal pipeline: the proxy counts it, captures it and sends it to all destinations, as for live traffic.
- **Repeat**: up to 100 times, with new placeholder values each time. For more, use the [load generator](load-generator.md). To send captured data again in its original timing, use [replay](replay.md).
- The request has the header `x-otel-swissknife-resend`. A proxy that receives this header forwards the request but does not capture it. Thus a resend through the proxy does not fill the captures with copies.

## Result

The **Sends** list keeps the newest sends. Each send shows:

- the request that the proxy sent: the target, the protocol and URL, the headers (secrets redacted), the item count, the size and the body as OTLP/JSON;
- the answer of the backend for each attempt: the state, the HTTP status or gRPC code, the message, the rejected count of a partial success, the answer body and the latency;
- a `curl` or `grpcurl` command line that sends the same request without the tool.

## API

- `GET /api/v1/compose/templates`, `GET /api/v1/compose/template?signal=&kind=`
- `POST /api/v1/compose/from-capture` (`{capture, seqs | trace_id | all}`): the captured items as OTLP/JSON
- `POST /api/v1/compose/send` (`{signal, otlp, edits, target: {destination}, route, repeat, processors}`). `processors` has the custom steps, in the format of `PUT /api/v1/processors`. The result has `items_in` (the items before the steps) and `steps` (the counters of each step).
- MCP: the tool `send_otlp` accepts the same `processors`. The example [composer-steps](../examples/composer-steps/send.sh) sends a template through a filter and a transform.
- `GET /api/v1/compose/results`: the newest sends
