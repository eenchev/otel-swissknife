# Performance

The proxy must never be the slow part of a flow. These parts keep it fast.

## Proxy

- The proxy forwards the original bytes of each request. It does not encode the data again.
- Each destination has its own queue and workers. A slow destination does not stop the others.
- The captures keep items in rings of a fixed size.

## UI

- **Big item lists:** The item list shows the newest 200 items as short rows, on a live stream. Click **Load 200 older items** to see more. A list of 100 items or more renders only the rows near the view, in a box that scrolls. Thus a list of thousands of items stays fast.
- **Fast feeds:** Above `ui.list_rate_limit` items per second, the list asks for a filter and shows the largest groups. See [Item feed](item-feed.md).
- **Pages that load when you open them:** The code of Send a sample, Pipeline, Settings, Agents and Test a Collector loads when you open the page for the first time. The first load of the UI is smaller (140 KB instead of 204 KB, before gzip).

## Benchmarks

Run all Go benchmarks:

```sh
make bench
```

The `bench` job of CI runs the same command on each pull request. The job fails when a benchmark fails. The job summary shows the numbers. The job does not compare the numbers with a limit, because the speed of CI machines changes.

| Benchmark | What it measures |
|---|---|
| `internal/e2e` `BenchmarkHandle` | The hot path of one request with 100 spans |
| `internal/capture` `BenchmarkOffer` | The capture side of the hot path: one span offered to the live tail and three captures, from 4 goroutines |
| `internal/capture` `BenchmarkFind` | The item list of a capture of 50,000 spans: the newest page, a text search, errors only |

A web test renders an item list of 5,000 items. It checks that fewer than 100 rows are in the page.
