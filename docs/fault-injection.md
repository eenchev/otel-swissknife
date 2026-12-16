# Fault injection

Each destination can inject faults on its sends, to test how exporters handle a misbehaving backend: their retries, backoff, timeouts and partial-success handling. Set faults in the destination form in the UI or in the config file:

```yaml
destinations:
  - name: hole
    type: blackhole        # faults work on any destination; a black hole needs no backend
    primary: true
    timeout: 5s
    faults:
      latency: 200ms         # added before every send
      jitter: 100ms          # plus up to this much more, at random
      error_percent: 10      # answer an error without sending
      error_code: unavailable
      timeout_percent: 5     # hang until the destination's timeout
      partial_percent: 10    # turn a success into partial success
      partial_rejected: 1    # items rejected (at most the request's)
      disabled: false        # pause the faults and keep the settings
```

The faults apply in this order: latency first, then a timeout or an error (in either case nothing is sent), else the real send, whose success may become a partial success.

| `error_code` | gRPC clients get | HTTP clients get | Retryable |
|---|---|---|---|
| `unavailable` (default) | UNAVAILABLE | 503 | yes |
| `resource_exhausted` | RESOURCE_EXHAUSTED | 429 | yes |
| `deadline_exceeded` | DEADLINE_EXCEEDED | 504 | yes |
| `internal` | INTERNAL | 500 | no |
| `invalid_argument` | INVALID_ARGUMENT | 400 | no |
| `unauthenticated` | UNAUTHENTICATED | 401 | no |

On the primary destination, clients get these answers as if a real backend sent them. On other destinations, the faults test the proxy's own retries, and the request list shows each outcome. Faults also apply to Composer sends that target the destination. In the destinations table, a destination with active faults shows a **faults** tag.
