# Compare destinations

Use the destination comparison to find out how backends handle the same telemetry. It sends the same captured items to 2 to 8 configured destinations. Then it compares the answers.

Use it to:

- Find the backend that rejects items, for example because of limits or a bad attribute.
- Compare a new backend with the current backend before you migrate.
- Compare the answer codes and errors of two protocols or two vendors.
- Compare the latency of the backends.

## How it works

1. The proxy reads the items of a capture or a live tail, in a time range.
2. It keeps the newest items, to a maximum of `limit` (default 1,000, maximum 10,000).
3. It puts the items into OTLP requests of `batch_size` items (default 100, maximum 1,000).
4. It sends all requests to each destination. It sends to the destinations at the same time.
5. It records the answer to each request and makes a list of the differences.

The comparison sends each request one time. It does not retry. It does not use the queue, the batching or the processors of the destination. It uses the endpoint, protocol, TLS, headers, compression, timeout, load balancing and faults of the destination. A disabled destination also gets the requests.

Each request has the header (or gRPC metadata) `x-otel-swissknife-compare: 1`. The requests do not go into the captures or the request log.

The comparison stops after 2 minutes. The requests that are not sent then count as failed. Only one comparison runs at a time. A second request while one runs gets 409 Conflict.

**CAUTION:** The comparison sends real data to the backends. A backend can charge for the data.

## Compare in the UI

1. Open a signal page and click **Insights**, then **Compare backends**.
2. Select the capture and, if necessary, a time range.
3. Select 2 to 8 destinations. The list shows the destinations that take the signal.
4. If necessary, change the number of items and the items per request.
5. Click **Compare backends**.

The lens and the result have the **live** mark: the comparison always sends real data. It does not simulate.

The **Differences** panel shows the list of differences. The **Answers** table shows the result of each destination.

## Result

For each destination, the result shows:

| Field | Function |
|---|---|
| `ok`, `partial`, `failed` | The number of requests with each answer. |
| `accepted`, `rejected` | The number of items. A failed request rejects all its items. |
| `latency_ms` | The average, median (`p50`) and maximum latency of the requests. |
| `codes` | The answer codes: the gRPC code, the HTTP status, or the state when there was no answer. |
| `errors` | The different error and partial success messages, with a count. The result shows a maximum of 10. |

The `differences` list compares each destination with the first one. It tells when the accepted items, the failed requests or the codes are different. It also shows the errors that only some destinations gave, and a destination that is 2 times slower (and 50 ms or more) than the fastest one.

## API and MCP

`POST /api/v1/compare` runs a comparison and gives the result. The body has:

- `capture`: the capture ID, or a live tail such as `tail-traces`.
- `source`: `memory` (the default) or `store`.
- `from`, `to`: optional RFC 3339 times that limit the items by capture time.
- `destinations`: the names of 2 to 8 configured destinations. Each destination must take the signal of the capture.
- `limit`, `batch_size`: see [How it works](#how-it-works).

```sh
curl -s localhost:8080/api/v1/compare -d '{
  "capture": "tail-traces",
  "destinations": ["backend", "vendor"],
  "limit": 500
}'
```

The MCP tool `compare_destinations` does the same. It is a write tool, because it sends data. Turn it off with the other write tools.

## Limits

- The API and MCP can only use the destinations of the config. They cannot send to other endpoints.
- A comparison does not change the live flow.
