# Sampling of the forwarded traces

This document tells how the proxy can drop part of the traces before it forwards them.

## Purpose

Use sampling to send fewer traces to a backend, and to test sampling settings before you use them in a Collector. Sampling is off by default. When sampling is off, the proxy forwards all data.

Sampling applies only to the forwarded data. The stats, the checks and the captures always see all data. The sampling of a capture (see [Capture](capture.md)) is a different function. It only changes what the UI keeps.

## Stages

The proxy has two stages. You can use one stage or the two stages. The stages run after the [transforms and filters](transforms-and-filters.md).

1. **Head sampling** keeps a percentage of the traces. The decision uses the hash of the trace ID. Thus all spans of a trace get the same decision, also on different requests. The hash is the same as the hash of the Collector `probabilistic` policy.
2. **Tail sampling** holds the spans of each trace for `decision_wait`. Then it runs the Collector `tail_sampling` policies on the trace, and forwards the trace if a policy keeps it. The policies use the same YAML as the Collector. Test the policies with **Simulate this change** first. See [Tail-sampling policies on captured traces](tail-sampling.md).

Sampling applies only to traces. Metrics and logs go through with no change.

## Tail sampling

- The client gets OK when the proxy holds the spans. The answer of the backend for these spans is not sent to the client.
- After `decision_wait`, the proxy sends the kept traces as a new request. The **Requests** view shows these requests with the transport `tail_sampling`. These requests do not have the headers of the client.
- A span that comes after the decision gets the decision of its trace. The proxy keeps a maximum of 100000 decisions.
- When the proxy holds `num_traces` traces, it decides the oldest trace at once.
- When you change the sampling or stop the proxy, the proxy decides all waiting traces first.
- The policies `rate_limiting`, `bytes_limiting` and `composite` are not supported. The proxy refuses them.

## Configuration

```yaml
sampling:
  head:
    sampling_percentage: 25   # 0 to 100
    hash_salt: ""             # optional, as in the Collector
  tail:
    decision_wait: 10s        # default 10s
    num_traces: 50000         # default 50000
    policies:                 # Collector tail_sampling policies
      - name: errors
        type: status_code
        status_code: {status_codes: [ERROR]}
```

To turn off a stage, remove its section. See the [tail-sampling example](../examples/tail-sampling/config.yaml).

## UI

Open **Pipeline > Sampling**. The card **Sampling of the forwarded traces** has these controls:

- **Head sampling**: the percentage of traces to keep. Empty turns head sampling off.
- **Tail decision wait**: for example `10s`.
- **Tail-sampling policies**: the Collector `tail_sampling` policies. An empty editor turns tail sampling off. **Example** puts example policies in the editor.

Click **Apply**. The card shows the counters. To keep the sampling after a restart, save the config file in **Settings**, or turn on `config_file.autosave`. The **unsaved changes** pill in the top bar shows that the file does not have the change yet. A reload of the config file (SIGHUP or the reload endpoint) sets the sampling of the file again. If the sampling does not change, its counters stay and the traces that wait for a decision stay.

## API

- `GET /api/v1/sampling` gives `head`, `tail` (with `policies_yaml`) and `stats`. A stage that is off is `null`. On Main, `stats` has the sums of all ingestors. Add `?instance=<ingestor_id>` for one ingestor.
- `PUT /api/v1/sampling` sets the two stages. The body has `head` and `tail` as in the answer, without `stats`. A stage that is not in the body is off. An incorrect value gives the error 400.

## MCP

The [MCP server](mcp.md) has the read tool `get_sampling` and the write tool `set_sampling`. `set_sampling` is not available when `read_only: true`.

## Metrics

| Metric | Labels | Function |
|---|---|---|
| `otel_swissknife_sampling_spans_total` | `stage` (`head`, `tail`), `decision` (`kept`, `dropped`) | Forwarded spans that the samplers kept or dropped. |
| `otel_swissknife_tail_sampling_traces_total` | `decision` | Traces that the tail sampler kept or dropped. |
| `otel_swissknife_tail_sampling_buffered_traces` | | Traces that wait for a decision. |

The **Sampling** row of the [Grafana dashboard](dashboards.md) shows these metrics.
