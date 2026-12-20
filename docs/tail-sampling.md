# Tail-sampling policies on captured traces

This document tells how to test the policies of the Collector `tail_sampling` processor on captured traces.

## Purpose

Tail-sampling policies are difficult to test. A wrong policy can drop the traces that you need, or keep too many traces. The [pipeline simulation](pipeline-simulation.md) runs your policies on traces that the proxy captured. It shows which traces the Collector would keep, and the decision of each policy. The simulator does not change the data or the forwarding. To use the policies on the forwarded traces, see [Sampling](sampling.md).

## How to use it

1. Open **Pipeline** from the ⚙ menu and select **Sampling**.
2. Paste the policies in **Tail-sampling policies**. You can paste a full Collector config, the body of a `tail_sampling` processor, or a list of policies. For a full config, the proxy uses the first `tail_sampling` processor.
3. Click **Simulate this change**. The **Simulation** stage opens with the policies in the draft.
4. Select a capture of traces, or **Live tails**.
5. Click **Run simulation**.

The **Tail sampling** card of the result shows these items:

- The number of traces and spans that the Collector would keep, as a count and a percentage.
- A table with the decisions of each policy.
- A list of the traces, with the result and the decision of each policy. Click a trace to open the trace view. Use **Kept** and **Not kept** to filter the list.

## Policies

The simulator uses the same YAML keys as the Collector.

| Type | Simulated |
|---|---|
| `always_sample`, `latency`, `status_code`, `span_count` | Yes |
| `string_attribute` (with `enabled_regex_matching` and `invert_match`), `numeric_attribute`, `boolean_attribute` | Yes. The policy examines the resource attributes and the span attributes. |
| `probabilistic` | Yes. It uses the same hash as the Collector (FNV-1a of `hash_salt` and the trace ID). Thus a trace gets the same decision as in the Collector. |
| `trace_state`, `trace_flags` | Yes |
| `ottl_condition` | Yes, with the OTTL of the proxy, for the `span` and `spanevent` conditions. |
| `and`, `not`, `drop` | Yes, with their sub-policies. |
| `rate_limiting`, `bytes_limiting`, `composite` | No. These policies depend on time and rate. The simulator shows the decision `skipped` and a warning. |

## Final decision

The simulator makes the final decision as the Collector does:

1. If a policy gives `dropped` or `inverted_not_sampled`, the trace is not kept.
2. If a policy gives `sampled` or `inverted_sampled`, the trace is kept.
3. In all other cases, the trace is not kept.

## Limits of the simulation

- The simulator uses the spans that are in the capture. The Collector uses the spans that arrive in `decision_wait`. If the capture does not have all spans of a trace, the decision can be different. The result shows "no root span in the capture" for these traces, and a warning.
- A capture with a filter or with sampling can keep only some spans of a trace. For a good simulation, use a capture without a filter, or the live tail.
- The simulator reads a maximum of 50000 spans from the capture.
- The simulator ignores `decision_wait`, `num_traces`, `sample_on_first_match` and the decision cache.

## API

`POST /api/v1/sampling/simulate` with this body:

```json
{"policies": "<YAML>", "capture": "<capture id, empty for the live tail>", "only": "sampled", "limit": 200}
```

`only` is empty, `sampled` or `not_sampled`. `limit` is the maximum number of traces in the list (default 200). The answer has `traces`, `spans`, `sampled_traces`, `sampled_spans`, `policies`, `warnings` and `items`. An incorrect policy gives the error 400. An unknown capture gives the error 404.

## MCP

The [MCP server](mcp.md) has the read tool `simulate_tail_sampling`. It is available also when `read_only: true`.

## Example

See [`examples/tail-sampling/`](../examples/tail-sampling/policies.yaml).
