# Item feed: the item list at high rates

A pipeline can send hundreds of items per second. The item list must stay fast, and it must not slow the proxy. This page tells how the UI and the API get the items of a capture, and what the UI does when the items come in too fast to read.

The counters, the charts and the Insights always count every item. Only the list of items and the item detail have limits.

## How the UI gets the items

1. The list asks for short **rows**, not for full items. A row has only the fields of the list columns: the time, the service, the name, the type, the backend answer and a few item fields. A row is much smaller than an item.
2. The list follows a **live stream** of rows (server-sent events). The stream first sends the newest 200 rows. Then, each second, it sends only the new rows and the new backend answers of rows that wait for one.
3. When the stream does not work, the list asks for the rows every 2 s. For example, the recorded demo has no stream.
4. The list keeps at most 2,000 rows while it follows the feed. **Load 200 older items** adds older rows below.
5. When you open an item, the item detail gets the full item (`GET /api/v1/captures/{id}/items/{seq}`). While the item waits for the backend answer, the detail gets it again every 2 s.
6. **Export JSONL** of the selected items downloads the full items from the proxy (`GET /api/v1/captures/{id}/export?seq=9,7,3`).

Other parts of the UI also poll. Two parts of a page that ask for the same path at the same time share one request. After a slow answer, the next poll waits longer: three times the time of the slow answer, at most 30 s.

## Too fast to list

The proxy counts how many items match the search of the list in the last 10 s. This is the **rate** of the feed. When the rate is more than `ui.list_rate_limit` (default 50 items/s), the list does not follow the feed:

- A note shows the rate and the limit.
- **Largest groups in the last minute** shows the items of the last minute by service and name, with the errors, the items per second and the share of each group. Click a group to filter the list by its service and name.
- **Show a snapshot** shows the newest 200 rows as a still page. **Refresh** takes a new snapshot. **Back to the groups** closes it. When the rate is more than 10 times the limit, there is no snapshot: add a filter first.

The rate counts the search and the filters (text, service, name, trace ID, backend answer, errors only). A filter that makes the rate less than the limit starts the live list again. The filters that are set show as chips below the search. Click a chip to remove its filter.

A time range with an end time (**To**) shows a fixed window. It has no limit, because the list then does not follow the feed.

Set the limit in the config file:

```yaml
ui:
  # Items per second above which the item list asks for a filter.
  # 0 = no limit.
  list_rate_limit: 50
```

The self-metric `otel_swissknife_capture_feed_rate` gives the rate of each capture. The dashboard shows it in the **captures** row (see [Self-metrics](self-metrics.md)).

## API

All item lists take the same filters: `q` (text), `trace_id`, `service` and `name` (exact, any case), `status` (backend answer: `ok`, `error`, `pending`, `partial`, `none`), `errors`, and `from` and `to` (RFC 3339 times of capture).

| Endpoint | What it gives |
|---|---|
| `GET /api/v1/captures/{id}/items` | Full items, newest first. |
| `GET /api/v1/captures/{id}/rows` | Short rows, newest first. Use it to scan many items. |
| `GET /api/v1/captures/{id}/groups` | The items of the last minute by service and name. `limit` sets the number of groups (default 20). |
| `GET /api/v1/captures/{id}/stream` | Server-sent events of rows, for the UI. At most 16 streams are open at a time. |
| `GET /api/v1/captures/{id}/items/{seq}` | One full item with its request. |

Paging of `items` and `rows`:

- `limit`: the number of items (default 100, at most 1,000).
- `before`: only items with a sequence number below it. When more items match, the answer has `next_before`. Ask again with `before=<next_before>` for the next page.
- `after`: only items with a sequence number above it. Use it to get only the new items since an earlier answer.

Each answer also has:

- `rate`: the items per second that match the filters (without the time and the paging bounds).
- `rate_limit`: `ui.list_rate_limit`.
- `notes`: explanations, for example when the feed is too fast, or when the capture keeps less than one minute of items at this rate.

Each `rows` event of the stream has `reset` (the rows replace the list), `items` (new rows), `updates` (new backend answers), `total`, `rate`, `rate_limit`, `notes` and `fast`. While `fast` is set, the stream sends no rows.

The MCP tools are `get_capture_items`, `get_capture_rows`, `get_capture_groups` and `get_capture_item` (see [MCP](mcp.md)).

## Speed

- A text search makes the search text of each item one time and keeps it. A search of 10,000 spans takes about 3 ms (it took 150 ms before).
- The proxy finds an item by its sequence number with a binary search.
- A search copies a small part of the buffer at a time. Thus new items do not wait for a slow search.

See also [Performance](performance.md) and [Capture](capture.md).
