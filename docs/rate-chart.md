# Rate chart

Each signal page has one rate chart of the last 5 minutes. The chart shows the flow, the problems and the changes together. The chart changes with the view below it, so that it shows the data of that view.

## Chart of each view

| View | Main line | Other lines | Key numbers |
|---|---|---|---|
| **Items**, **Insights** and the views of one signal | Items per second | `errors/s` (traces and logs), `dropped/s` | now, peak/s, error %, failed % |
| **Requests** | `requests/s` | `rejected/s`: the requests that the proxy refused | requests/s now, peak/s, items per request, p95 latency, failed % |
| **Breakdown** | `bytes/s` (uncompressed) | None | throughput now, peak/s, size per item, size per request |
| **Flame graph** (profiles) | `profiles/s` | None | profiles/s now, peak/s, profiles received, requests |

The title of the chart tells what the chart shows, for example **Requests, last 5 minutes**.

## Lines of the Items view

| Line | Color | Contents |
|---|---|---|
| Items per second | Blue, with area | The spans, data points, log records or profiles that the proxy received |
| `errors/s` | Red | The error items: spans with status ERROR, or log records with severity ERROR or higher. Only traces and logs have this line. |
| `dropped/s` | Orange | The items that a destination failed or rejected (also partial success), plus the requests that the proxy refused. Each destination counts its own items: when two destinations fail the same item, the item counts two times. The **failed %** number divides by the sends, so it stays at 100% or less. |

All lines use the same scale. Move the pointer on the chart to see all values of one second.

## Event marks

A dashed vertical line with a dot shows an event. Move the pointer on the dot to see the text. The tooltip of the chart also shows the events near the pointer.

| Mark | Color | Event |
|---|---|---|
| `reload` | Grey | The proxy read the config file again (SIGHUP, the reload endpoint or **Reload** in Settings). A failed reload also has a mark. See [config reload](config-reload.md). |
| `fault_on`, `fault_off` | Orange | [Fault injection](fault-injection.md) started or stopped on a destination |
| `down` | Red | A destination failed a send for the first time after the start or after an `up` mark. The text has the error. |
| `up` | Green | A destination that was down answers OK again |

The destination marks show on the charts of the signals of that destination. The proxy keeps the last 50 events of each signal. **Reset counters** also removes them. If the reset does not work, the chart shows the error under its title. The recorded demo cannot reset counters, so there the chart shows a message that tells this.

## Key numbers

The column on the right of the chart shows the numbers of the view (see the table above):

- **now**: the value per second, as an average of the last 10 seconds.
- **peak/s**: the highest second of the main line in the window, with its time.
- **items per request**, **size per item**, **size per request**: averages of the complete seconds of the window.
- **p95 latency** (Requests): the 95th percentile of the send latency to all destinations in the window. The value is an estimate from latency buckets.
- **error %** (traces and logs): the error items as a percentage of all items in the window.
- **failed %** (Items and Requests): the items that the destinations failed or rejected, as a percentage of all items sent to the destinations in the window. Each destination counts its own sends, so the total is never more than 100%. When the signal goes to two or more destinations, a line for each destination shows its own failed %. Move the pointer on a line to see the item counts.

On a narrow screen, the numbers go below the chart.

## API

`GET /api/v1/stats/{signal}` has the data of the chart:

- Each `history` point has `rejected` (requests) and `failed` (items), with `items`, `errors`, `requests` and `bytes`.
- `events` has the marks of the window: `t` (Unix seconds), `kind` and `text`.
- `latency_p95_ms` is the p95 send latency. It is not there when the proxy sent nothing in the window.
- `destinations` has one entry for each destination that got items in the window: `name`, `items` (sent to it) and `failed` (failed or rejected). The failed % of a destination is `failed / items`. The total is the sum of `failed` divided by the sum of `items`.

The MCP tool `get_signal_stats` gives the same data.

The Grafana dashboard has the same numbers in the **Failed items %** panel of the destinations row (see [dashboards](dashboards.md)).
