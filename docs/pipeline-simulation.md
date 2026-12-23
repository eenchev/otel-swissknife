# Pipeline simulation

This document tells how to test a draft pipeline on captured data before you apply it.

## Purpose

The pipeline simulation is the one dry run of the proxy. It runs all the stages together. It shows what happens to captured data from the receiver to each destination. The [span-metrics preview](span-metrics.md) is the only other preview, because span metrics are not a stage of the forwarding path.

The simulation runs in memory. It sends no data to a destination, and it does not change the live pipeline, the captures or the stats. The same capture and the same pipeline always give the same result.

## Stages

The simulation runs these stages in this sequence. These are the stages of the forwarding path.

| Stage | What the simulation does |
|---|---|
| Input | Makes the export requests again from the captured items. The items of one received request become one request. |
| Transforms and filters | Runs each enabled step, one at a time. It counts the items that each filter removes and the items that each transform changes. |
| Sampling | Runs head sampling, then tail sampling, on full traces. All spans of a trace in the capture get one decision, as after the decision wait. It counts the spans that each decision keeps or drops, with the policy that decided. |
| Routing | Sends each request to each enabled destination that takes its signal. It counts the items that no destination takes. |

For each destination, the simulation also does these steps:

| Step | What the simulation does |
|---|---|
| Load balancing | Splits the items over the backends of `load_balance.endpoints`, with the same hash and routing (`trace_id`, `service`, `round_robin`) as the destination. For `load_balance.dns`, it uses the backends of the [DNS answers](#dns-answers). |
| Batching | Groups the requests as the batcher does: one open batch for each signal and each set of values of the `forward_headers`, closed at `max_items`, `max_size` or `timeout`. The receive times of the capture are the arrival times. The headers are the headers that the capture recorded. |
| Queue and retries | Replays the requests in time through the queue (`queue.size`, `queue.workers`), the batcher and the retries (`retry`), with the answers of the backend. See [Queue and retries](#queue-and-retries). |
| Backend limits | Counts the items that the [backend limits](limits.md) would refuse, for each rule. A request (or batch) over `max_request_size` counts all its items. |

## Use the UI

1. Open **Pipeline** from the ⚙ menu and select **Simulation**. A thin line sets the tab apart because it is not a stage of the live flow.
2. The **Draft pipeline** editor shows the live pipeline as YAML. Change it.
3. In the row under the editor, select a capture, or **Live tails** for the live tails of all signals.
4. Click **Run simulation** in the same row.

The **Dry run: sends nothing** badge is always on the panel. The result tells how many captured items the simulation used and that no data was sent.

The result has two tables:

- **Stages**: the items, requests and traces after each stage, for the live pipeline (**Current**) and the draft. **Change** is the difference in items. **Why** lists the reasons of the draft, with the item count of each reason.
- **Destinations**: what each destination would send, for the live pipeline and the draft, after batching. **Backends and reasons** shows the split of a load-balanced destination, the signals that the destination does not take and the items over a backend limit.

Notes above the tables tell what the simulation cannot model, for example a load balancer with a DNS resolver.

When the draft has tail-sampling policies and the capture has traces, the result also has a **Tail sampling** card. It lists each trace with the decision of each policy. Use **All**, **Kept** and **Not kept** to filter the list. Click a trace to open the trace view.

When the draft has transforms or filters, the result also has an **Item changes** card for each signal of the draft. The card runs the draft steps of that signal on the 50 newest items of the capture. For each item it shows **dropped**, **changed** or **unchanged**, and the attributes that changed.

To start again from the live pipeline, click **Reset**.

### Simulate this change

The **Transforms**, **Sampling** and **Destinations** stages each have a **Simulate this change** button. It opens the simulation with the draft of that stage in the draft pipeline:

- **Transforms**: the draft steps, as `processors`.
- **Sampling**: the head-sampling percent and the tail-sampling policies, as `sampling`.
- **Destinations**: the backend limits form, as `limits`.

The other sections of the draft are the live pipeline. Click **Run simulation** to see the effect of the change.

## The draft

The draft is YAML with one or more of these sections. A section that is not in the draft is the same as in the live pipeline.

| Section | Format |
|---|---|
| `processors` | The [transforms and filters](transforms-and-filters.md#configuration) section of the config file. |
| `sampling` | The [sampling](sampling.md) section of the config file. |
| `destinations` | The `destinations` section of the config file. The simulation uses the routing and sending fields: `name`, `type`, `enabled`, `signals`, `primary`, `load_balance`, `batch`, `forward_headers`, `queue`, `retry`, `timeout` and `faults`. |
| `limits` | The [backend limits](limits.md) section of the config file. |
| `resolve` | The DNS answers: for each `load_balance.dns` name, the list of backends. Only the simulation uses this section. |

### Queue and retries

The simulation replays the requests at their receive times. Each worker sends one request or batch at a time. A worker waits during the retry backoff, as in the forwarder. A request that comes when `queue.size` requests wait is dropped (**queue full**).

The answers of each send come from one of these sources, in this sequence:

1. The `faults` of the destination ([fault injection](fault-injection.md)). A hash of the send and the attempt selects the errors and timeouts, so each run gives the same result.
2. The answers of the capture for a destination with the same name. A send that took 3 attempts in the live flow fails 2 times, then gets its last answer.
3. No answers: each send is OK at once.

The retries follow `retry` of the draft: `initial_interval`, `max_interval` and `max_elapsed_time`, and `enabled` (by default off for the primary destination). The simulation does not add jitter. A send fails in the end (**send failed**) when the answer is not retryable, the retries are off, or the next wait goes over `max_elapsed_time`. A send that takes longer than `timeout` is a timeout, which is retryable.

The **Destinations** table shows for each destination the attempts, the retried sends, the largest number of waiting requests, the longest delay from the arrival of a request to the end of its send, and the source of the answers.

### DNS answers

The simulation does not do DNS lookups. For a load balancer with `load_balance.dns`, it uses the answer in `resolve`. The live pipeline has the backends that the live load balancers have now. The draft template shows them. A draft with `resolve` replaces all live answers. To test a scale-up, add backends to the answer. When `resolve` has no answer for a name, a note tells you to add it.

An empty draft compares the live pipeline with itself. The live draft does not show headers, TLS settings or credentials. See the [example draft](../examples/pipeline-simulation/draft.yaml).

## API

| Method and path | Function |
|---|---|
| `GET /api/v1/pipeline/simulate/draft` | The live pipeline as draft YAML, in `draft`. |
| `POST /api/v1/pipeline/simulate` | Runs the simulation. The body is `{"capture": "", "draft": "<yaml>"}`. An empty `capture` uses the live tails. |

The answer has `current` and `draft` reports, with `stages`, `destinations` (each with `delivery`: `answers`, `attempts`, `retried`, `failed`, `queue_full`, `max_queue`, `max_delay_ms`) and `notes`, and the number of items used (`items`). The simulation reads at most 20,000 items, the newest first. When a capture has more, `capped` is `true`. An incorrect draft gets the status 400 with the error. See [examples/pipeline-simulation/simulate.sh](../examples/pipeline-simulation/simulate.sh).

## MCP

The [MCP server](mcp.md) has the read tools `get_pipeline_draft` and `simulate_pipeline` in the `processing` group. They are available also when `read_only: true`, because the simulation sends nothing.

## Limits

- The capture keeps secret header values as `<redacted>`. When a destination forwards such a header, the simulation puts requests with different values into one batch. A note shows this.
- Tail sampling has no decision wait in the simulation. A trace that is not complete in the capture can get another decision in the live path.
- The capture keeps one answer for each request and destination, and not the answer of each attempt. It does not keep `RetryInfo`, so `RESOURCE_EXHAUSTED` is not retryable and the throttle delay of the backend is not used.
- The simulation uses the receive times of the capture. A capture with sampling or a cap has fewer requests than the live flow, so the queue is less full.
- To get the answers of real backends, use a [replay](replay.md) to a destination.
