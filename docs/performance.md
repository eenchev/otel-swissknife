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
| `internal/archive` `BenchmarkAppend` | The durable append of events to the shared archive, with file storage |
| `internal/findstore` `BenchmarkCommit` | One commit of the findings of a partition at its full share of the caps |
| `internal/capture` `BenchmarkFind` | The item list of a capture of 50,000 spans: the newest page, a text search, errors only |

To compare two versions of the shared storage, run these commands on the same machine, before and after the change:

```sh
go test -run '^$' -bench BenchmarkCommit -benchtime 10x -count 5 -benchmem ./internal/findstore
go test -run '^$' -bench BenchmarkAppend -benchtime 50x -count 5 -benchmem ./internal/archive
go test -run '^$' -bench BenchmarkHandle -benchtime 2000x -count 5 -benchmem ./internal/e2e
```

These numbers compare code only. They use local files and one machine, thus they do not tell the capacity of a production cluster.

A web test renders an item list of 5,000 items. It checks that fewer than 100 rows are in the page.

## Load measurements

`make perf` builds the program and measures real processes in the two setups: one standalone process, and a cluster with Main, two ingestors, two analyzers and 8 partitions. The storage of the cluster is S3 in the memory of the test, and each call takes 10 to 20 ms, as with a real S3. A capture keeps the last 100,000 spans, and a user reads the API at the same time. The test prints the rates, the latency, the CPU, memory and garbage collection of each process, the storage calls, the lag and the API times.

```sh
make perf                                         # 30 s for each workload
make perf PERF_TIME=10m PERF_ONLY="bulk, 40/s"    # one long run
```

These are the results of one computer with 4 CPU cores (2026-12-23, 25 s for each workload). The clients, the storage and all processes use the same 4 cores. Use the numbers to compare versions and workloads. They do not tell the capacity of a production cluster.

| Workload | Setup | Requests/s | Spans/s | MiB/s | Answer p50 / p95 / p99 | Peak memory |
|---|---|---|---|---|---|---|
| 5 spans, 200 requests/s | Standalone | 195 | 974 | 0.2 | 0.5 / 0.6 / 0.8 ms | 228 MiB |
| | Cluster | 193 | 965 | 0.2 | 186 / 321 / 334 ms | Main 115, ingestor 86, analyzer 137 MiB |
| 5 spans, 128 clients | Standalone | 20,005 | 100,023 | 21.8 | 5.3 / 15 / 22 ms | 894 MiB |
| | Cluster | 514 | 2,570 | 0.6 | 250 / 265 / 329 ms | Main 279, ingestor 90, analyzer 248 MiB |
| 500 spans, 40 requests/s | Standalone | 39 | 19,373 | 4.1 | 2.1 / 3.2 / 5.0 ms | 945 MiB |
| | Cluster | 39 | 19,284 | 4.1 | 191 / 323 / 332 ms | Main 937, ingestor 97, analyzer 678 MiB |
| 500 spans, 32 clients | Standalone | 1,800 | 900,088 | 190 | 12 / 51 / 94 ms | 1,541 MiB |
| | Cluster | 104 | 52,185 | 11 | 331 / 358 / 371 ms | Main 919, ingestor 152, analyzer 946 MiB |
| 5,000 spans (2.5 MiB), 8 clients | Standalone | 152 | 761,314 | 382 | 45 / 116 / 156 ms | 1,363 MiB |
| | Cluster | 23 | 114,975 | 58 | 364 / 437 / 466 ms | Main 1,188, ingestor 328, analyzer 962 MiB |

- **Standalone:** The proxy answers a client before the inspection. When the inspection cannot keep up, the proxy forwards the request without it and counts it as **Not inspected**. With 500 and 5,000 spans at full speed, this was about 3 of 4 requests. In the other workloads it was none.
- **Cluster:** The client waits for the commit in the shared storage, which takes 190 to 360 ms here. One client connection thus sends 3 to 5 requests/s. For a higher rate, use larger batches or more connections. The ingestors dropped nothing, and the analyzers were 1 second behind at the end of each run. After the load, all events were complete in 4 to 7 seconds.
- **Storage calls** do not grow with the rate: 40 to 50 writes and 120 to 170 reads per second in each workload.
- **Memory:** A capture of 100,000 spans is the largest part. In runs of 4 to 6 minutes with 20,000 spans/s, the memory after a garbage collection returned to the same level (about 450 MiB in the standalone process). The process used up to 1.7 GiB, because a save of the capture keeps the old spans for a short time.
- **API:** Lists, statistics and the overview answer in 2 to 50 ms at the 95th percentile, and in 80 to 210 ms when the load uses all cores. A text search reads the full capture: with 100,000 spans it takes 0.3 to 1.7 seconds. Set a smaller `max_items`, or add a filter for the service or the name.
- **Browser:** Chrome drew 60 frames per second without a long task (50 ms) for one minute on each page: the overview, the traces and the health page with 1,000 spans/s, and the live list with 40 spans/s. The memory of the page was 3 to 4 MiB and stayed level.
