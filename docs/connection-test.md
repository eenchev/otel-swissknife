# Connection test

The connection test checks the path from the proxy to a destination, one step at a time. When a step fails, the test tells you the usual cause and the fix. Use it to find problems with TLS, mTLS, bearer tokens and API keys before you send data.

The test sends no telemetry. For an OTLP destination, it sends one **empty** export request. Backends accept an empty request, so the test checks the protocol, the path and the credentials without data.

## Run a test

- In **Destinations**, click **Test** on a destination.
- In the destination form, click **Test connection**. The test uses the values in the form, also before you save them.
- With the API: `POST /api/v1/destinations/test` with a destination config as the body. Header values and the Kafka password shown as `<redacted>` take the current value of the destination with the same name.

A test stops after 20 seconds.

## Steps

| Step | What it checks |
|---|---|
| DNS | The host name resolves. The step is not done for an IP address. |
| TCP connect | The proxy can open a connection to the host and the port. |
| TLS | The TLS handshake, the server certificate chain, the host name, and the client certificate (mTLS). |
| OTLP export | An empty export request with the headers of the destination (for example `authorization` or an API key). |
| Kafka | The brokers accept the connection and SASL, and the topics exist. |

Each step has a state:

- **ok**: the step passed.
- **warn**: the step passed, but there is a possible problem.
- **fail**: the step failed. The test stops for this endpoint.
- **skip**: the step does not apply.

For a load-balancing destination, the test checks each backend: the static endpoints, or the addresses of the DNS name, at most 5.

## TLS details

The TLS step shows the TLS version, the cipher, and the server certificate chain: subject, issuer, DNS names and validity dates. When the proxy does not trust the certificate, the test shows the chain anyway, so you can find the CA to put in `tls.ca_file`.

The TLS step also shows if the server asked for a client certificate, and if the proxy sent one.

The TLS step gives a warning in these conditions:

- The server certificate expires in less than 14 days.
- The server asked for a client certificate, and the destination has none.
- The destination uses plaintext, but the server accepts TLS.

## Usual problems

| Message | Usual cause and fix |
|---|---|
| `no such host` | The DNS name does not resolve. Check the name or use the full name. |
| `connection refused` | Nothing listens on the port. OTLP/gRPC is usually 4317, OTLP/HTTP 4318. |
| `i/o timeout` | A firewall or a network policy blocks the connection, or the address is wrong. |
| `first record does not look like a TLS handshake` | The server uses plaintext. Use `http://`, or set `tls.insecure: true` for gRPC. |
| `certificate signed by unknown authority` | Set `tls.ca_file` to the CA that signed the server certificate. |
| `certificate is valid for ..., not ...` | The endpoint host name is not in the certificate. Use a name from the chain. |
| `certificate required`, `bad certificate` | The server requires mTLS. Set `tls.cert_file` and `tls.key_file`. |
| `server preface`, `frame too large` | The port does not speak gRPC. It can be OTLP/HTTP, or the TLS setting is wrong. |
| HTTP 401 or gRPC `Unauthenticated` | The backend does not accept the credentials. Check the header name and value. |
| HTTP 403 or gRPC `PermissionDenied` | The credentials are valid but do not give access. |
| HTTP 404 or 405 | The path is wrong. OTLP/HTTP sends to `<endpoint>/v1/<signal>`. |
| gRPC `Unimplemented` | The server does not have the OTLP service for this signal. Check the port. |
| SASL error | Kafka does not accept the SASL mechanism, the user name or the password. |
| `UNKNOWN_TOPIC_OR_PARTITION` | The Kafka topic does not exist, and the broker does not make topics automatically. |
