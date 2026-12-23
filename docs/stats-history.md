# Stats history

The proxy keeps two types of data, each for its own time:

- **Raw items**: the spans, data points, log records and profiles of the captures and the live tails. Raw items use much space. The [retention](retention.md) removes them after `storage.raw.max_age` (default 24h).
- **Stats history**: the statistics of each signal, summed for each step (1 minute, 1 hour). The history uses little space and stays much longer (default 7 days of 1m steps and 90 days of 1h steps).

Thus you can see the rates, the errors and the top services of the last weeks, also when the raw items of that time are gone.

## Configuration

```yaml
storage:
  data_dir: /var/lib/otel-swissknife
  raw:
    max_age: 1h      # the raw items, in memory and in the store
    max_size: 1GiB
  stats:
    enabled: true    # the default
    resolutions:
      - { step: 1m, keep: 7d }
      - { step: 1h, keep: 90d }
    top_keys: 100    # the top services, names, flows and metrics of each hour
```

- `resolutions`: the steps, the smallest step first. Each step is a whole number of minutes. Each step is a multiple of the step before it. The first step is 5m or less, because the per-second stats stay for 5 minutes only.
- `keep`: the time that the proxy keeps the rows of the step. It is at least the step.
- `top_keys`: the length of each top list of one step of 1h or more. Keys outside the top go away at the end of the step.
- `enabled: false` turns the history off. The API then answers 404 for the history.

The history goes in the same store as the captures (see [storage](storage.md)):

| Store | Where the history goes |
|---|---|
| `file` | `<data_dir>/stats/<step seconds>/<start>.jsonl.gz`. One file holds 60 steps (1 hour of 1m steps). |
| `s3` | `<prefix>stats/<step seconds>/<start>.jsonl.gz`, next to `<prefix>captures/` |
| `sqlite` | The `history` table of the same database |
| No store | In memory. The history goes away at a restart. |

The `encryption_key` of the file and S3 stores also encrypts the history files.

## What a step has

Each step has these values for each signal:

- The requests, the items, the bytes, the error items, the refused requests and the failed items.
- The samples of the profiles.
- The buckets of the send latency and of the span duration. The proxy calculates the p50, p95 and p99 of any range from the buckets.
- The items sent to each destination, and the items that it failed.
- The events of the step: config reloads, faults on or off, destinations down or up.

The steps of 1h or more also have the top lists:

| List | Contents |
|---|---|
| `service` | The items of each service |
| `name` | The items of each span name, metric name, severity or sample type |
| `flow` | The items of each [pipeline-map](pipeline-map.md) flow: service → sender → receiver |
| `metric_series` | The series of each metric (the highest value of the step) |

## How it works

- Each minute, the proxy sums the per-second stats of the minute into one row. It adds the row into the row of the hour.
- At the end of an hour, the proxy writes the row of the hour, with the top lists.
- Each minute, the proxy removes the rows that are older than `keep`.
- A step with no traffic writes no row.
- After a restart, the proxy reads the minutes of the current hour again from the store. It also writes the rows of the hours that ended while it was stopped. The top lists of these minutes are lost.
- **Reset** on the rate chart sets the live counters to zero. The history stays. To remove the history, use `DELETE /api/v1/stats/history` or the MCP tool `delete_stats_history`.
- The history work runs on its own timer. It does not slow down the forwarding.

## Space on disk

The space depends on the number of signals, destinations and keys, not on the traffic. These numbers are estimates for 4 signals and 3 destinations, before compression:

| Step | Size of one row | Per day | For the default `keep` |
|---|---|---|---|
| 1m | about 1.5 KiB | about 2 MiB | about 15 MiB (7 days) |
| 1h | about 1.5 KiB, plus the top lists (up to 60 KiB with `top_keys: 100`) | up to 1.5 MiB | up to 130 MiB (90 days) |

The files are compressed with gzip. Usually they are 5 to 10 times smaller. `GET /api/v1/storage` gives the real size of each step.

## UI

The rate chart of each signal page has a **time range** control: **Last 5 minutes** (live, one point for each second), **Last hour**, **Last 24 hours**, **Last 7 days** and **Last 30 days**. A longer range reads the history and shows one point for each step, as the average per second of the step. The browser keeps your choice. See [rate chart](rate-chart.md).

- A grey area with the text **raw data expired** shows the time before the raw retention. The stats of that time stay, but you cannot open its items.
- **Breakdown** shows the top names and services of the range from the history.
- At the end of the item list, a note tells when the older items expired.

## API

- `GET /api/v1/stats/{signal}/history`: the history of one signal. Parameters:
  - `range`: the time back from now, for example `1h`, `24h` or `7d`. The default is `1h`.
  - `from` and `to`: RFC 3339 times. `from` wins over `range`.
  - `step`: one of the configured steps, for example `1h`. The default is the smallest step that keeps the range and gives 1500 points or less.
  - `top`: the length of each top list (default 20).

  The answer has `points` (one for each step; the counts are the totals of the step), `totals` (the sums, the p95 latency, the span duration percentiles, the destinations and the events), `top`, `step_seconds`, `history_from` and `raw_horizon` (the oldest capture time that has raw items).
- `DELETE /api/v1/stats/history`: removes the history. On Main, it removes the history of all ingestors and analyzers ([Remove the stats history](cluster.md#remove-the-stats-history)).
- `GET /api/v1/storage`: also gives `raw` (`max_age`, `max_size`, `horizon`) and `history` (for each step: `step`, `keep`, `rows`, `bytes` and `from`). The file and S3 stores give `rows: -1`, because they do not read the files to count the rows. Their `from` is the start of the oldest file.

## MCP

The [MCP server](mcp.md) has the read tool `get_stats_history` and the write tool `delete_stats_history`. `get_storage` also gives the raw retention and the history.

## Self-metrics

| Metric | Description |
|---|---|
| `otel_swissknife_stats_history_writes_total{result}` | The rows written to the history, with `result` `ok` or `error` |
| `otel_swissknife_stats_history_bytes{step}` | The stored size of the history of each step |

The metrics are in the `captures` group of the [self-metrics](self-metrics.md). The `captures` row of the [Grafana dashboard](dashboards.md) shows them.
