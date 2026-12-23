# Receiver authentication, TLS and CORS

By default, the receivers have no authentication. Anyone who can reach a receiver port can send data. On a non-loopback address, the receiver card shows this as a yellow **Unauthenticated** warning, and the proxy logs a warning at start. On a loopback address (`127.0.0.1`, `::1`, `localhost` or a name that ends with `.localhost`), only programs on the same computer can send. Then the card shows a grey line and the proxy logs no warning. On a loopback address, the OTLP/HTTP receiver also refuses a `Host` header that is not a loopback name (see [DNS rebinding](security.md#dns-rebinding)).

## Bearer tokens

Set `tokens` on a receiver. A sender must then send one of the tokens:

- OTLP/HTTP: the header `Authorization: Bearer <token>`. Without it, the receiver answers `401`.
- OTLP/gRPC and OTel Arrow: the metadata `authorization: Bearer <token>`. Without it, the receiver answers `UNAUTHENTICATED`.

The proxy counts each refused request in `otel_swissknife_rejected_requests_total` with `reason="unauthenticated"` (see [Self-metrics](self-metrics.md)). The `received` row of the dashboard shows it in **Rejected requests by reason**.

The proxy compares the tokens in constant time. Use `${env:NAME}` or `${file:/path}` for each token. A save from the UI keeps these references in the file.

## TLS and mTLS

Set `tls` on the gRPC, HTTP or Arrow receiver. `cert_file` and `key_file` are necessary. The proxy reads the files again when they change, so a renewed certificate needs no restart. Add `client_ca_file` for mTLS: each sender must then show a client certificate that this CA signed. With `client_cert: optional`, a sender can connect without a certificate. Thus `optional` is not authentication.

The tokens and the TLS settings come from the config file only (see [Endpoint lock](security.md#endpoint-lock)). The receiver card shows them in grey, with a lock. The API does not show the tokens.

The Jaeger UDP receivers cannot have tokens or TLS.

## CORS

Browser apps (for example the OpenTelemetry JS SDK) need CORS to send to the OTLP/HTTP receiver. Set `cors` on the `http` receiver, or open **CORS for browser apps** on the receiver card:

- `allowed_origins`: the origins that can send, for example `https://app.example.com`. `*` allows all origins.
- `allowed_headers`: request headers in addition to `Content-Type`, `Content-Encoding` and `Authorization`.
- `max_age`: how long, in seconds, a browser keeps the preflight answer.

A preflight (`OPTIONS`) request needs no token. You can change CORS in the UI, with the API (`PUT /api/v1/receivers/http`) and with the MCP tool `update_receiver`.

## Example

See [examples/receiver-auth](../examples/receiver-auth/config.yaml).

```yaml
receivers:
  grpc:
    listen: 0.0.0.0:4317
    tokens: ["${env:OTLP_TOKEN}"]
    tls: { cert_file: /certs/tls.crt, key_file: /certs/tls.key, client_ca_file: /certs/ca.crt }
  http:
    listen: 0.0.0.0:4318
    tokens: ["${env:OTLP_TOKEN}"]
    cors: { allowed_origins: ["https://app.example.com"], max_age: 600 }
```
