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
| `internal/archive` `BenchmarkCommit` | The same on a store that takes 30 ms for each call, for events of 1 KiB, 100 KiB and 2.5 MiB and 1, 4 and 16 partitions |
| `internal/findstore` `BenchmarkCommit` | One commit of the findings of a partition at its full share of the caps |
| `internal/model` `BenchmarkUnmarshal` | The decode of a request with 500 spans, with the fast decoder and with the protobuf library |
| `internal/parity` `BenchmarkInspect` | The work of an analyzer for one request with 500 items, from its bytes to the findings. `OSK_BENCH_CAPTURE=1` also captures each item |
| `internal/capture` `BenchmarkFind` | The item list of a capture of 50,000 spans: the newest page, a text search, errors only |

To compare two versions of the shared storage, run these commands on the same machine, before and after the change:

```sh
go test -run '^$' -bench BenchmarkCommit -benchtime 10x -count 5 -benchmem ./internal/findstore
go test -run '^$' -bench BenchmarkAppend -benchtime 50x -count 5 -benchmem ./internal/archive
go test -run '^$' -bench BenchmarkCommit -benchtime 2s -benchmem ./internal/archive
go test -run '^$' -bench BenchmarkHandle -benchtime 2000x -count 5 -benchmem ./internal/e2e
```

These numbers compare code only. They use local files and one machine, thus they do not tell the capacity of a production cluster.

A web test renders an item list of 5,000 items. It checks that fewer than 100 rows are in the page.

## Load measurements

`make perf` builds the program and measures real processes in the two setups: one standalone process, and a cluster with Main, two ingestors, two analyzers and 8 partitions. The storage of the cluster is S3 in the memory of the test, and each call takes 10 to 20 ms, as with a real S3. A capture keeps the last 100,000 items, and a user reads the API at the same time. The test prints the rates, the latency, the CPU, memory and garbage collection of each process, the segments and the time of each stage of their write, the storage calls, the data that waits, the lag and the API times.

```sh
make perf                                         # 30 s for each workload
make perf PERF_TIME=10m PERF_ONLY="bulk, 40/s"    # one long run
make perf PERF_SPLIT=1                            # one CPU each for clients, storage, ingestors and the rest
make perf PERF_BIN=/tmp/otel-swissknife-0.4.0     # measure another version
make perf PERF_SIGNAL=logs                        # traces (default), metrics, logs or profiles
```

With `PERF_SPLIT=1` (Linux, 4 CPU cores), the clients, the storage and the ingestors do not take CPU time from each other.

These are the results of one computer with 4 CPU cores (2026-12-23, 15 s for each workload, before the [faster analyzers](#analyzers-before-and-after)). The clients, the storage and all processes use the same 4 cores. Use the numbers to compare versions and workloads. They do not tell the capacity of a production cluster.

| Workload | Setup | Requests/s | Spans/s | MiB/s | Answer p50 / p95 / p99 | Peak memory |
|---|---|---|---|---|---|---|
| 5 spans, 200 requests/s | Standalone | 191 | 956 | 0.2 | 0.6 / 0.8 / 1.0 ms | 144 MiB |
| | Cluster | 191 | 953 | 0.2 | 60 / 84 / 89 ms | Main 59, ingestor 49, analyzer 108 MiB |
| 5 spans, 128 clients | Standalone | 19,027 | 95,137 | 20.8 | 5.7 / 15 / 22 ms | 819 MiB |
| | Cluster | 2,388 | 11,942 | 2.6 | 52 / 80 / 95 ms | Main 69, ingestor 60, analyzer 484 MiB |
| 500 spans, 40 requests/s | Standalone | 38 | 18,900 | 4.0 | 2.3 / 3.2 / 5.1 ms | 920 MiB |
| | Cluster | 38 | 18,838 | 4.0 | 54 / 83 / 87 ms | Main 56, ingestor 55, analyzer 584 MiB |
| 500 spans, 32 clients | Standalone | 1,606 | 802,953 | 170 | 13 / 57 / 101 ms | 1,476 MiB |
| | Cluster | 381 | 190,282 | 40 | 83 / 116 / 130 ms | Main 459, ingestor 115, analyzer 1,052 MiB |
| 5,000 spans (2.5 MiB), 8 clients | Standalone | 139 | 694,898 | 348 | 51 / 120 / 154 ms | 1,334 MiB |
| | Cluster | 63 | 316,571 | 159 | 123 / 188 / 224 ms | Main 55, ingestor 267, analyzer 969 MiB |

- **Standalone:** The proxy answers a client before the inspection. When the inspection cannot keep up, the proxy forwards the request without it and counts it as **Not inspected**. With 500 and 5,000 spans at full speed, this was about 3 of 4 requests. In the other workloads it was none.
- **Cluster:** The client waits for the commit in the shared storage, which takes 50 to 190 ms here. For a higher rate, use larger batches or more connections. The ingestors refused and dropped nothing.
- **Lag:** The events of the last 11 to 17 seconds were not yet complete at the end of a run. At a fixed rate, all events were complete 4 to 7 seconds after the load. At full speed with 500 and 5,000 spans, the ingestors are faster than the analyzers, and the backlog grows: it was empty 11 and 38 seconds after the load.
- **Storage calls** do not grow with the rate: about 40 writes per second for each ingestor, and 90 to 100 writes and 140 to 260 reads per second for the cluster.
- **Memory:** A capture of 100,000 spans is the largest part. In runs of 4 to 6 minutes with 20,000 spans/s, the memory after a garbage collection returned to the same level (about 450 MiB in the standalone process). The process used up to 1.7 GiB, because a save of the capture keeps the old spans for a short time.
- **API:** Lists, statistics and the overview answer in 2 to 50 ms at the 95th percentile, and in 80 to 210 ms when the load uses all cores. A text search reads the full capture: with 100,000 spans it takes 0.3 to 1.7 seconds. Set a smaller `max_items`, or add a filter for the service or the name.
- **Browser:** Chrome drew 60 frames per second without a long task (50 ms) for one minute on each page: the overview, the traces and the health page with 1,000 spans/s, and the live list with 40 spans/s. The memory of the page was 3 to 4 MiB and stayed level.

## Ingestion: before and after

An ingestor answers a client only after the [durable commit](ingest.md#durable-acknowledgement). This section compares version 0.4.0 with version 0.5.0. The commit protocol, the delivery guarantee and the limits of the memory are the same in both.

The runs used `PERF_SPLIT=1`: one core for the clients, one for the storage, one for the two ingestors, and one for Main and the two analyzers. Each call to the storage takes 10 to 20 ms.

| Workload | Version | Requests/s | Spans/s | Answer p50 / p95 / p99 | CPU of an ingestor for each span | Writes/s of an ingestor |
|---|---|---|---|---|---|---|
| 5 spans, 200 requests/s | 0.4.0 | 187 | 937 | 187 / 321 / 335 ms | 56 µs | 13 |
| | Next | 190 | 952 | 59 / 83 / 88 ms | 68 µs | 39 |
| 5 spans, 128 clients | 0.4.0 | 482 | 2,412 | 255 / 343 / 351 ms | 25 µs | 8 |
| | Next | 2,187 | 10,933 | 54 / 93 / 102 ms | 15 µs | 40 |
| 500 spans, 40 requests/s | 0.4.0 | 37 | 18,646 | 207 / 340 / 350 ms | 5.8 µs | 13 |
| | Next | 38 | 18,846 | 53 / 80 / 84 ms | 4.6 µs | 38 |
| 500 spans, 32 clients | 0.4.0 | 92 | 46,091 | 351 / 377 / 385 ms | 4.4 µs | 8 |
| | Next | 387 | 193,490 | 80 / 114 / 124 ms | 1.9 µs | 38 |
| 5,000 spans, 8 clients | 0.4.0 | 15 | 75,975 | 511 / 728 / 761 ms | 6.2 µs | 18 |
| | Next | 42 | 210,074 | 187 / 275 / 325 ms | 2.3 µs | 28 |

The peak memory of an ingestor did not grow in any workload (73 MiB for small requests, 119 MiB for 500 spans, 266 MiB for 5,000 spans). At most 20 MiB waited for a commit, in both versions. With shared cores, the results are similar: 507 to 2,388, 98 to 381 and 22 to 63 requests/s in the three workloads at full speed. The standalone mode is the same: in five pairs of runs with 5 spans, the mean was 17,400 requests/s before and 17,200 after, and one run differs from the next by up to 20%.

### Where the time went

The metric `otel_swissknife_ingest_archive_stage_duration_seconds` measures each stage of a segment write. Mean times in milliseconds, with shared cores:

| Workload | Version | Open segment | Compression | Data upload | Manifest |
|---|---|---|---|---|---|
| 5 spans, 200 requests/s | 0.4.0 | 297 | 0.3 | 17 | 16 |
| | Next | 46 | 0.2 | 17 | 17 |
| 500 spans, 32 clients | 0.4.0 | 285 | 6 | 19 | 18 |
| | Next | 30 | 3 | 19 | 18 |
| 5,000 spans, 8 clients | 0.4.0 | 245 | 16 | 19 | 18 |
| | Next | 25 | 14 | 20 | 19 |

What changed:

- **Sealing.** 0.4.0 waited until a segment was 200 to 300 ms old, also when no other request came. Now the time counts from the last seal, thus a request after a quiet time does not wait. The default is 50 ms.
- **Partitions.** Full segments all went to one partition, whose commits are in order. Now each full segment moves to the next partition, and the partitions compress and commit at the same time. In `BenchmarkCommit` with events of 100 KiB, 4 partitions wrote 1,037 MB/s instead of 118 MB/s.
- **One payload.** An event with OTLP protobuf had its payload two times. Now it has it one time.
- **One inspection.** The ingestor looked for problems in each request, and the analyzers did it again. Now only the analyzers do it.
- **Fewer copies.** The body of a request and an event get memory of the correct size at the start, and segments use their buffers again.

### Latency and cost

`ingest.segment.max_age` is the time between two segments of an ingestor. Each segment is two writes, and a bucket bills each write. The number of writes grows with the ingestors, not with the requests. An ingestor without requests writes no segments.

| `max_age` | Answer p50 / p95 / p99, 200 requests/s | Requests/s, 128 clients | Writes/s of an ingestor |
|---|---|---|---|
| 0.4.0, `200ms` | 187 / 321 / 335 ms | 482 | 13 |
| `200ms` | 135 / 225 / 235 ms | 1,090 | 20 |
| `100ms` | 85 / 130 / 137 ms | 1,434 | 24 |
| `50ms` (default) | 60 / 84 / 89 ms | 2,068 | 39 |
| `25ms` | 47 / 62 / 67 ms | 2,266 | 75 |

For example, at 0.005 USD for 1,000 writes, one busy ingestor costs about 500 USD each month at `50ms`, 310 USD at `100ms` and 170 USD in version 0.4.0. When the storage is slow, the segments grow and the writes decrease ([store latency](shared-storage.md#store-latency)).

## Analyzers: before and after

This section compares the version with the faster ingestion (above) with the version after it. The delivery guarantee is the same: an analyzer saves the captures, commits the findings, and only then moves the checkpoints.

The runs used `PERF_SPLIT=1` and `PERF_ONLY="bulk, full speed"`: 30 s of requests with 500 items from 32 clients, and one CPU core for Main and the two analyzers together. The ingestors take more than this one core can process, thus a backlog grows. The last column is the time until this backlog was empty, after the load.

| Signal | Version | Items/s processed | CPU of the analyzers for each item | Peak memory of an analyzer | Backlog empty after |
|---|---|---|---|---|---|
| Spans | Before | 61,693 | 14.4 µs | 1,332 MiB | 140 s |
| | After | 94,761 | 8.1 µs | 968 MiB | 39 s |
| Data points | Before | 60,684 | 12.4 µs | 957 MiB | More than 300 s |
| | After | 99,626 | 6.5 µs | 726 MiB | 68 s |
| Log records | Before | 81,101 | 11.2 µs | 1,179 MiB | More than 300 s |
| | After | 110,255 | 6.5 µs | 870 MiB | 63 s |
| Profile samples | Before | 123,425 | 6.1 µs | 2,323 MiB | 60 s |
| | After | 231,608 | 2.5 µs | 2,453 MiB | 9 s |

One run differs from the next by up to 20%, and more in short runs. With shared cores (no `PERF_SPLIT`, 15 s), the two analyzers processed 124,961 spans/s before and 178,770 after, and the backlog was empty after 15 s and 5 s. The rates of the standalone process are the same within this difference. With small requests, its peak memory decreased from about 1,360 to about 390 MiB.

What changed:

- **Binary captures.** An analyzer made JSON from each captured item, at each save. Now a capture keeps an item as OTLP protobuf, and the store has the same bytes ([segments](storage.md#segments)).
- **No second encoding.** The analyzer copies the bytes of an item from the request. It does not encode the decoded item again. The [duplicate detector](duplicates.md) makes its hash from the values of the decoded item, without an encoding.
- **Less work for the garbage collector.** A captured item is one block of memory, not a tree of objects.
- **A faster decoder.** The proxy decodes traces, metrics and logs with its own code. The protobuf library decodes the requests that this code does not know, for example with new fields.
- **All cores.** An analyzer decoded the events one after the other. Now it decodes and inspects one event for each CPU core at the same time.

### Inspection without copies

After these changes, the largest part of the inspection was the decoding: an analyzer made new objects and copied each string of each item, looked at them, and then removed them. Now the objects point into the received bytes, and the analyzer uses their memory again for the next request. An inspection copies only what it keeps: a new name, a new attribute value, a finding or a captured item. A test sends 400 requests with each kind of problem, and compares the results with the ones of normal objects.

These runs are later than the table above and used the same workload, one run for each line:

| Signal | Version | Items/s processed | CPU of the analyzers for each item | Memory that an analyzer allocates | Backlog empty after |
|---|---|---|---|---|---|
| Spans | Before | 94,012 | 9.3 µs | 246 MiB/s | 41 s |
| | After | 110,032 | 7.0 µs | 155 MiB/s | 45 s |
| Data points | Before | 78,219 | 8.8 µs | 132 MiB/s | 122 s |
| | After | 121,518 | 5.6 µs | 104 MiB/s | 48 s |
| Log records | Before | 102,488 | 7.5 µs | 189 MiB/s | 85 s |
| | After | 115,720 | 5.7 µs | 134 MiB/s | 51 s |
| Profile samples | Before | 215,350 | 2.9 µs | 110 MiB/s | 6 s |
| | After | 211,756 | 2.8 µs | 105 MiB/s | 7 s |

The computer was slower than for the table above: compare only the two versions. `BenchmarkInspect` measures the inspection alone, with one core and without captures: 4.2 µs before and 2.7 µs after for a span, 3.6 and 1.9 µs for a data point, 2.9 and 1.8 µs for a log record. A profile did not change: the protobuf library decodes it, and its items share one large dictionary.

What else changed: the search for personal data looks one time at the bytes of a value, and then runs only the detectors that can match. The cardinality counts the resource attributes of data points together, and the duplicate detector uses fewer maps.

## Kafka log

With [`kafka_log`](kafka-log.md), a Kafka topic is the durable log, and the analyzers write the archive. This section compares it with the default log in the shared storage (S3). It is the same build, only the setting changes.

The runs used `PERF_SPLIT=1` for 30 s. Three real Kafka 4.4 brokers used the same core as the test storage, on one machine and thus without a network between them. The topic had 8 partitions, 3 replicas and `min.insync.replicas=2`. The requests have 500 items, from 32 clients, except where the table shows 5 spans.

| Workload | Log | Items/s accepted | Answer p50 / p95 / p99 | Items/s processed | CPU of the analyzers for each item |
|---|---|---|---|---|---|
| Spans | S3 | 143,000 | 115 / 141 / 154 ms | 101,000 | 6.9 µs |
| | Kafka | 144,000 | 113 / 193 / 234 ms | 82,000 | 9.0 µs |
| Data points | S3 | 185,000 | 83 / 115 / 123 ms | 131,000 | 5.3 µs |
| | Kafka | 259,000 | 61 / 105 / 123 ms | 118,000 | 6.3 µs |
| Log records | S3 | 178,000 | 87 / 119 / 130 ms | 136,000 | 4.7 µs |
| | Kafka | 234,000 | 69 / 112 / 133 ms | 100,000 | 7.0 µs |
| Profile samples | S3 | 237,000 | 60 / 100 / 108 ms | 228,000 | 2.7 µs |
| | Kafka | 504,000 | 31 / 48 / 58 ms | 261,000 | 2.7 µs |
| 5 spans, 200 requests/s | S3 | 976 | 59 / 83 / 88 ms | 996 | 105 µs |
| | Kafka | 978 | 7 / 11 / 23 ms | 978 | 67 µs |
| 5 spans, 128 clients | S3 | 9,700 | 59 / 102 / 111 ms | 10,300 | 35 µs |
| | Kafka | 30,800 | 20 / 35 / 44 ms | 27,000 | 25 µs |

The two lines for spans are the mean of two runs, the others are one run. One run differs from the next by up to 20%.

- **Answers.** At a low rate, an answer takes 7 ms instead of 59 ms. With small requests, the same clients send three times more.
- **Throughput.** With large requests, one core for the ingestors is the limit with Kafka. With the S3 log, the clients wait for the storage. For spans, the two limits were equal here.
- **The analyzers.** With Kafka, they use 20 to 50% more CPU for each span, data point and log record at full speed. They now write the archive, which the ingestors did before, and they save the captures more frequently. The inspection of an event costs the same. A longer `analyzer.checkpoint_interval` saves the captures less frequently.
- **Storage calls.** The cluster made 20 to 25 writes each second instead of about 90.
- **Memory.** The ingestors used the same memory. A capture of 100,000 profile samples is large with the two logs: an analyzer used 2.6 to 3.0 GiB, and up to 5 GiB while it processed the backlog. Use a smaller `max_items` for profiles.
- **Cold brokers.** Directly after their start, the brokers needed much more CPU, and the answers took up to 20 times longer in the first minute. We started the measurement after a first run.

Thus Kafka gives faster answers and more throughput for the ingestors, but the analyzers need more cores than with the S3 log.

## What limits it now

- **Captures on Main.** Main reads the newest items of all analyzers together ([limit of a capture](cluster.md#limit-of-a-capture)). One refresh of a capture of 20,000 items, after each analyzer saved 5,000 new items (`BenchmarkRefresh` in `internal/capture`), took 30 ms with 2 analyzers, 57 ms with 8 and 142 ms with 24. When Main decoded the items of all analyzers, it took 38, 129 and 421 ms.
- **The analyzers.** Ingestion is still faster than the processing: the ingestors took 145,000 to 190,000 spans, data points or log records each second with one core, and Main and two analyzers processed 110,000 to 120,000 with one core. The backlog is safe in the storage, but it must be empty before the end of `retention.max_age`. An analyzer uses 6 to 7 µs of CPU for each item, or 3 µs for each profile sample. Give the analyzers more cores than the ingestors, watch the backlog on the Cluster page, and add analyzers.
- **The storage latency.** A commit is two calls, one after the other: the data, then the manifest. With 15 ms for each call, no answer is faster than about 30 ms. This order is the durability guarantee. A [Kafka log](#kafka-log) replaces these calls.
- **The CPU of the ingestor.** With batches of 500 spans, it uses about 2 µs for each span. Most of it decodes the protobuf data.
- **The partitions.** A partition commits its segments in order. In `BenchmarkCommit` with 30 ms for each call, 1 partition gives about 250 MB/s, 4 give 1,000 MB/s, and 16 give 1,100 to 1,300 MB/s, where the 4 cores are the limit. These are bytes before compression. The rate of an ingestor thus grows with the partitions until the CPU is full.
