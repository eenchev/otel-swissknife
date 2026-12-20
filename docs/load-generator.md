# Load generator

The load generator sends a composed OTLP request again and again, at a set rate. Use it to test a destination, a collector or the proxy itself.

## Use the load generator

1. Open **Send a sample** from the ⚙ menu. In the **Compose** tab, write the request, or select a template. To make each request new, use the placeholders (`{{now}}`, `{{trace_id}}`, `{{span_id}}`, `{{seq}}`) and the edits (new IDs, timestamps to now, service name). See [Resend and composer](resend-and-composer.md).
2. In the send options, click **Load**. The load generator sends the request of the editor.
3. Select the route and the target: a configured destination, or the proxy pipeline.
4. In the **Load generator** card, set the rate, the duration, the number of requests and the number of workers. An empty duration or number of requests has no limit.
5. Click **Start load**.

The table shows each run: the requests sent, the items, the bytes, the errors, the actual rate, and the average and maximum latency. Click **Stop** to stop a run.

## Settings

| Setting | Function |
|---|---|
| `rate` | The target rate in requests per second. Necessary. At most 10000. |
| `duration_s` | Stop after this number of seconds. At most 24 hours. |
| `requests` | Stop after this number of requests. |
| `workers` | The maximum number of requests in flight. Default 4, at most 64. |
| `capture` | The proxy route only: keep the requests in the captures. The default is no, so that the load does not push the real data out of the buffers. |

If you set no duration and no number of requests, the run stops after 60 seconds. If you set the two, the run stops at the first limit.

If the target is slow, the workers cannot keep up with the rate. The load generator does not drop requests: it sends them later. Then the actual rate is lower than the target rate.

At most 4 runs can run at the same time. The proxy keeps the last 20 runs.

## Targets

- **A configured destination** (route `direct`): The load generator sends to the destination directly, with its address and credentials. You cannot give an address that is not in the configuration file (see [Config reload and endpoint lock](config-reload.md)).
- **The proxy pipeline** (route `proxy`): The requests go through the pipeline like received data. The proxy counts them, applies the transforms and the sampling, and sends them to all destinations. The receiver statistics show them with the transport `loadgen`.

Each request has the header `x-otel-swissknife-resend: loadgen`. Thus another OTEL SwissKnife does not capture the load.

## API

| Method and path | Function |
|---|---|
| `POST /api/v1/loads` | Start a run. The body is the composer request (`signal`, `otlp`, `edits`, `route`, `target`, `processors`) and the settings above. Custom steps (`processors`) need the route `direct`. |
| `GET /api/v1/loads` | The runs, newest first. |
| `GET /api/v1/loads/{id}` | One run. |
| `POST /api/v1/loads/{id}/stop` | Stop a run. |

The proxy checks the request before it starts a run. A request that is not valid OTLP/JSON, or that has an unknown placeholder, gets 400.

```bash
curl -X POST localhost:8080/api/v1/loads -d '{
  "signal": "traces", "otlp": "...", "route": "direct", "target": {"destination": "collector"},
  "rate": 200, "duration_s": 120, "workers": 8, "edits": {"new_ids": true}
}'
```

## MCP

The MCP server has the tools `start_load`, `list_loads`, `get_load` and `stop_load` (see [MCP server](mcp.md)). `start_load` is a write tool. A read-only MCP server does not have it.
