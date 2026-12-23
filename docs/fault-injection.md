# Fault injection

Each destination can inject faults into its sends. Use this to test how exporters handle a backend that does not operate correctly: their retries, back-off, timeouts and partial-success handling. Set the faults in the destination form of the UI or in the configuration file:

```yaml
destinations:
  - name: hole
    type: blackhole        # faults work on all destinations; a black hole needs no backend
    primary: true
    timeout: 5s
    faults:
      latency: 200ms         # added before each send
      jitter: 100ms          # plus a random value up to this
      error_percent: 10      # answer an error and do not send
      error_code: unavailable
      timeout_percent: 5     # wait until the timeout of the destination
      partial_percent: 10    # change a success into a partial success
      partial_rejected: 1    # rejected items (maximum: the items in the request)
      enabled: true         # false: stop the faults and keep the settings
```

The proxy applies the faults in this sequence:

1. The latency.
2. A timeout or an error. In these two conditions, the proxy sends nothing.
3. If there is no timeout or error, the real send. A successful send can then become a partial success.

| `error_code` | gRPC clients get | HTTP clients get | Retry permitted |
|---|---|---|---|
| `unavailable` (default) | UNAVAILABLE | 503 | yes |
| `resource_exhausted` | RESOURCE_EXHAUSTED | 429 | yes |
| `deadline_exceeded` | DEADLINE_EXCEEDED | 504 | yes |
| `internal` | INTERNAL | 500 | no |
| `invalid_argument` | INVALID_ARGUMENT | 400 | no |
| `unauthenticated` | UNAUTHENTICATED | 401 | no |

On the primary destination, clients get these answers as from a real backend. On other destinations, the faults test the retries of the proxy, and the request list shows each result. Faults also apply to Composer sends to the destination. In the destinations table, a destination with active faults shows a **faults** tag.

When you turn faults on or off on a running destination, the [rate chart](rate-chart.md) of its signals shows a mark. When a send fails after a success, the chart shows a `down` mark. The next success shows an `up` mark.
