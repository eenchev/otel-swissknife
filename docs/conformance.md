# OTLP conformance tests

The conformance suite checks the OTLP behavior of the receivers and of the forwarding path. It runs in CI on each pull request and on each push to `main`.

The suite has two parts:

- **In-process cases.** A test client sends to the proxy, and the proxy forwards to a fake backend. The fake backend counts each attempt and answers by a script. These cases run in the `test` job.
- **Collector cases.** A real OpenTelemetry Collector sends to the proxy, and the proxy forwards to a second Collector. These cases run in the `conformance` job, once for each Collector version.

## Support matrix

### Receivers

| Transport | Payload | Compression | Signals | Result |
|---|---|---|---|---|
| gRPC | protobuf | none, gzip, zstd, snappy | traces, metrics, logs, profiles | accepted, forwarded once |
| OTLP/HTTP | protobuf | none, gzip, zstd, snappy | traces, metrics, logs, profiles | accepted, forwarded once |
| OTLP/HTTP | JSON | none, gzip, zstd, snappy | traces, metrics, logs, profiles | accepted, forwarded once |

### Destinations

| Protocol | Compression | Signals | Result |
|---|---|---|---|
| `grpc` | none, gzip, zstd, snappy | traces, metrics, logs, profiles | sent once, `grpc-encoding` set |
| `http/protobuf` | none, gzip, zstd, snappy | traces, metrics, logs, profiles | sent once, `Content-Encoding` and `Content-Type` set |
| `http/json` | none, gzip, zstd, snappy | traces, metrics, logs, profiles | sent once, `Content-Encoding` and `Content-Type` set |

### Refused requests

The proxy refuses these requests. It sends nothing to the backend.

| Request | gRPC answer | HTTP answer |
|---|---|---|
| Body that is not valid protobuf or JSON | `InvalidArgument` | 400 |
| Body over `max_request_size` | `ResourceExhausted` | 413 |
| Body over `max_request_size` after decompression | — | 413 |
| Content type that is not protobuf or JSON | — | 415 |
| Unknown `Content-Encoding` | — | 415 |
| Method that is not `POST` | — | 405 |

### Partial success and retries

| Backend answer | Proxy retries | Client gets | Attempts at the backend |
|---|---|---|---|
| Partial success, 1 item rejected | on | success with `partial_success`, 1 rejected | 1 (no resend) |
| `Unavailable` two times, then success | on | success | 3 |
| `InvalidArgument` (permanent) | on | `InvalidArgument` / 400 | 1 |
| `Unavailable` | off (primary default) | `Unavailable` / 503 | 1 (the client retries) |

The partial-success cases run for each receiver transport and each signal. The retry cases run for each destination protocol, with gRPC and OTLP/HTTP clients.

### Collector versions

Collector A uses its OTLP exporter to send to the proxy. The proxy forwards to Collector B. Collector B writes the data to a file. Each item must arrive exactly one time.

| Collector A exporter | Payload | Compression | Proxy destination |
|---|---|---|---|
| `otlp_grpc` | protobuf | none, gzip, zstd, snappy | `grpc` |
| `otlp_http` | protobuf | gzip, zstd, snappy | `grpc` |
| `otlp_http` | JSON | none | `grpc` |
| `otlp_grpc` | protobuf | gzip | `http/protobuf`, `http/json` |

Each case sends traces, metrics and logs. A separate case sends profiles, with the `service.profilesSupport` feature gate on both Collectors.

The tests use the core distribution (`otelcol`). [`tools/otelcol-versions.txt`](../tools/otelcol-versions.txt) lists the versions and the SHA-256 of each archive: the newest release, and the releases 5 and 10 minor versions before it. The [`otelcol-update`](collector-compatibility.md#update-policy) workflow updates the list when a new Collector release comes out. Each version runs all cases: traces, metrics, logs and profiles.

Older builds call the exporters `otlp` and `otlphttp`. The test reads the names from `otelcol components`, thus it works with both names.

## Test names

Each case name tells the transport, the payload, the signal and the compression. For example:

```text
TestConformanceInbound/transport=http/json/payload=json/signal=logs/compression=zstd
TestConformanceRetry/destination=http/protobuf/transport=grpc/payload=protobuf/signal=traces/compression=none/backend=unavailable-twice/proxy-retry=on
TestConformanceCollector/collector=otlp_http/payload=json/compression=none/destination=grpc
```

Each failure message starts with `expected:` and tells the expected behavior and the result. When a Collector case fails, the log also shows the output of the Collector.

## Run the tests

To run the in-process cases:

```sh
go test -run TestConformance ./internal/e2e
```

To run all cases against a Collector version from the list:

```sh
make conformance OTELCOL_VERSION=0.162.0
```

The target downloads the Collector to `bin/`, checks its SHA-256 and sets `OSK_OTELCOL`. To use a Collector that you have, set `OSK_OTELCOL` to its path. Without `OSK_OTELCOL`, the Collector cases skip.

## Add a Collector version

1. Get the SHA-256 of `otelcol_VERSION_linux_amd64.tar.gz` from the release.
2. Add the line `VERSION SHA256` to `tools/otelcol-versions.txt`.
3. Remove the oldest line when the list has more than three versions.
4. Update the table in this document.

The `conformance` job reads the list, thus you do not change the workflow.

## Limits

- The suite does not test TLS. The [receiver authentication](receiver-auth.md) tests do that.
- The Collector cases do not test partial success or retries, because a Collector backend cannot give these answers on request. The in-process cases test them.
- The suite tests the core distribution only. The OTLP receiver and exporters are the same in the contrib distribution.
