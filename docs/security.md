# Security

This document tells how the proxy and the MCP server protect the UI, the API and the data. A person who can use the UI or the API can see the captured data and change the flow. Thus, protect the UI as you protect the backends.

## Default: localhost only

By default, the UI and the API listen on `127.0.0.1:8080`, without sign-in. Use the default only on your own computer, or with `kubectl port-forward`.

To open the UI on a network, set [UI sign-in](ui-auth.md) (`ui.auth`) and TLS (`ui.tls`, or a TLS proxy in front of the UI).

## Browser guards

The proxy applies these guards to all UI and API requests. They do not change clients that are not browsers, for example `curl`, scripts and the MCP server.

| Guard | What it stops |
|---|---|
| **DNS rebinding**: When the UI listens on a loopback address, the `Host` header must be `localhost`, a name that ends with `.localhost`, or a loopback address. Other names get 403. On other addresses, set `ui.allowed_hosts` to accept only your names (see [DNS rebinding](#dns-rebinding)). | A web page on another domain that changes its DNS to `127.0.0.1` (or to the address of the proxy) and then reads or changes the proxy. |
| **Cross-site requests**: A browser request from another origin with `POST`, `PUT`, `PATCH` or `DELETE` gets 403. The proxy uses the `Sec-Fetch-Site` and `Origin` headers. | A web page that sends a form or a `fetch` to the proxy with your sign-in (CSRF). This guard also applies without sign-in, because a web page can send requests to `localhost`. |
| **Security headers**: `Content-Security-Policy` (only the scripts of the UI), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`. | Scripts from other places in the UI, and the UI in a frame of another page. |

If you open the UI through a name that points to `127.0.0.1` (for example an `/etc/hosts` entry), use `localhost` or `127.0.0.1` in the address instead.

## DNS rebinding

In a DNS rebinding attack, a web page makes its own domain name resolve to the address of a service on your computer or network. The browser then sends the requests of the page to the service. The `Host` header of these requests has the name of the attacker. Each HTTP listener checks this header:

| Listener | On a loopback address | On another address |
|---|---|---|
| UI and API | Only `localhost`, `*.localhost` and loopback addresses | All names. With `ui.allowed_hosts`, only these names and IP addresses |
| OTLP/HTTP receiver (also Zipkin and Prometheus remote write) | Only `localhost`, `*.localhost` and loopback addresses | All names (use tokens) |
| OpAMP | Only `localhost`, `*.localhost` and loopback addresses | All names (use `opamp.server.tokens`) |
| MCP server | Only `localhost`, `*.localhost` and loopback addresses | All names. With `allowed_hosts`, only these names and IP addresses |

A refused request gets 403. An IP address in the `Host` header is always accepted on a non-loopback address, because DNS rebinding needs a name. gRPC listeners do not need the check, because a web page cannot send gRPC.

`ui.allowed_hosts` is a list of host names, without a port. `*.example.com` accepts the names below `example.com`:

```yaml
ui:
  listen: 0.0.0.0:8080
  allowed_hosts: [osk.example.com, otel-swissknife.observability.svc]
```

Also put the names of probes and scrapers in the list, if they use a name. Kubernetes probes and Prometheus use the IP address of the pod, thus they do not need an entry.

The [reload endpoint](config-reload.md) can use `GET`. A cross-site `GET` is not stopped. A reload only reads the file again, thus this is safe, but use `POST` (the default).

## Sign-in

- Basic auth compares the user name and the password in constant time. A password can be a bcrypt hash (`password_hash`). An unknown user name also does a bcrypt check, thus the time of the answer does not show which user names exist.
- After 10 wrong basic passwords in one minute, a client address gets `429 Too Many Requests` until the minute ends. See [UI sign-in](ui-auth.md#basic-auth).
- The OIDC sign-in uses the authorization code flow with PKCE, a state value and a nonce. Only verified e-mail addresses in `allowed_emails` or `allowed_domains` can sign in.
- The session cookie is signed (HMAC-SHA256) and has an expiry. It is `HttpOnly`, `SameSite=Lax`, and `Secure` on HTTPS. The signature covers the name of the cookie, thus the short sign-in cookie cannot be used as a session.
- Set `ui.auth.session_secret` to keep sessions after a restart. Without it, the proxy makes a random secret at each start.

## Metrics path

- The metrics path has no authentication by default. The metrics contain no telemetry payloads and no secrets, but they show the names of destinations, processors and captures.
- `telemetry.metrics.prometheus.auth` protects it in all roles with bearer tokens or basic auth, and `telemetry.metrics.prometheus.tls` adds HTTPS and mTLS to the separate listener. The proxy compares the tokens in constant time. See [Authentication of the metrics path](self-metrics.md#authentication-of-the-metrics-path).
- The ingestors and the analyzers have no API: their listener serves only the metrics and the health checks.

## Endpoint lock

The UI, the API and the MCP server cannot send data to an address that is not in the configuration file. Resend, the Composer, replay, the load generator and the connection test use only configured destinations and black holes. An edit cannot change the address or the credentials of a destination or a receiver. An edit also cannot change a destination from the file into a black hole. You can edit all the other settings in the UI, the API and the MCP server: request size limits, Arrow streams, CORS, signals, protocol options, compression, timeout, queue, retry times, load-balancing routing and DNS interval, forwarded headers, batching and fault injection. See [config reload and endpoint lock](config-reload.md).

A destination endpoint must not contain a user name or a password (`https://user:pass@host`), a query (`?api_key=...`) or a fragment, because the UI shows endpoints. Put credentials in `headers`, from `${env:VAR}` or `${file:/path}`. See [credentials](credentials.md).

## Secrets

- The UI, the API, the MCP server and `GET /api/v1/config` show destination headers, receiver tokens, the Kafka passwords, the S3 secret key and the sign-in secrets as `<redacted>`.
- The Composer shows all header values of a destination as `<redacted>`.
- Request records, captures and capture bundles show a received header as `<redacted>` when:
  - its name is `Authorization`, `Proxy-Authorization`, `Cookie` or `Set-Cookie`;
  - its name contains `token`, `secret`, `key`, `auth`, `pass`, `session`, `credential`, `signature`, `dsn`, `api`, `bearer`, `jwt`, `license` or `private`;
  - its value looks like a credential: a scheme and a token (`Bearer abc`), a URL with a user name (`https://key@host`), or a word of 20 or more characters with letters and digits.
- These headers always show their value: `:authority`, `host`, `user-agent`, `content-type`, `content-encoding`, `content-length`, `accept`, `accept-encoding`, `grpc-accept-encoding`, `grpc-encoding`, `grpc-timeout`, `te`, `traceparent` and `tracestate`.
- A capture bundle masks the values of the capture filter rules on attributes with a secret key. See [capture bundles](bundles.md).
- Save to file keeps the `${env:VAR}` and `${file:/path}` references. It never writes the values.
- The captured data can contain personal data. Use the [PII scanner](pii.md) to find it, and a transform to remove it.

## Config file writes

The proxy writes only the `--config` file (and `<config>.bak`), with mode 0600. When the proxy started without `--config`, **Save** writes a new file: the path must be relative to the working directory (no `..`), the name must end with `.yaml` or `.yml`, and the file must not exist.

## User input cannot read variables or files

Only the text of the configuration file can read an environment variable or a file, with `${env:VAR}` and `${file:/path}`. Values that come from the UI, the API or the MCP server cannot:

- **Save** and autosave write `${` in a new or changed value as `$${`. A reload reads `$${...}` as the text `${...}`. Thus a black hole named `${file:/etc/passwd}`, or an OTTL statement with `${env:TOKEN}`, stays that text after a reload. A test (`TestSaveEscapesNewReferences`) makes sure of this.
- The OTTL transforms and filters use only the standard OTTL functions and converters. None of them reads an environment variable or a file, or connects to the network.
- The Composer placeholders (`{{now}}`, `{{trace_id}}` and the other ones) make times, ids and sequence numbers only.
- The Collector config lint and the Collector config generator do not expand references. The generator writes header values as new `${env:...}` names, never as values.
- An edit cannot set a TLS file (`ca_file`, `cert_file`, `key_file`) or a header, because these are part of the endpoint lock.
- An error message about a reference gives the file path or the variable name, never the value.

## Input limits

- OTLP/HTTP and the HTTP bridges: at most `receivers.http.max_request_size` (default 16MiB), also after decompression (gzip, zstd or snappy).
- OTLP/gRPC: at most `receivers.grpc.max_request_size` (default 16MiB) after decompression.
- Prometheus remote write: at most 4,194,304 native histogram buckets in one request, with the empty buckets of the gaps.
- API request bodies: at most 1 MiB, or 32 MiB for the Composer.
- Jaeger UDP datagrams: at most 64 KiB, the UDP limit.
- Kafka messages: at most 16 MiB. The receiver does not decode a larger message, and counts it as rejected (`too_large`).
- OpAMP messages: at most 8 MiB.
- gRPC messages with zstd compression: a zstd window of at most 8 MiB. A small message cannot make the decoder allocate a large window.
- Capture bundle import: at most 64 MiB and 1,000,000 items. The proxy counts the items before it decodes them.

## Bad requests

A panic in a gRPC request, in a Jaeger UDP datagram or in a Kafka message does not stop the proxy. The proxy logs the panic with its stack. A gRPC client gets the code `Internal`. For HTTP requests, the Go HTTP server does the same.

The decoders of Jaeger, Zipkin, Prometheus remote write and OTLP profiles have fuzz tests.

## Receiver authentication

The receivers have no authentication by default. Set `tokens` (bearer tokens) or `tls.client_ca_file` (mTLS) on each receiver that is on a network. The **Receivers** stage of the **Pipeline** page shows a warning on each receiver without them. See [Receiver authentication, TLS and CORS](receiver-auth.md).

## OTel Arrow receiver

The OTel Arrow receiver is off by default. A bad Arrow batch gets the status `INVALID_ARGUMENT`. When the Arrow library panics on a bad batch, the proxy also sends `INVALID_ARGUMENT`, and the stream continues.

The Arrow library (arrow-go v18.9) reads the vector lengths in the metadata of a batch and allocates memory for them before it checks them. Thus a small, crafted batch can ask for many GiB. The memory limit of the Arrow decoder (70 MiB for each stream) does not stop this. Before the library reads a batch, the proxy checks the metadata of each Arrow IPC message:

- Each message and each body must fit in the payload.
- Each vector and each string must fit in its message.
- The field tree has at most 64 levels and 65,536 tables.

A batch that fails the check gets the status `INVALID_ARGUMENT`. A test changes each 4-byte place of good batches to a large value. Without the check, one such batch of about 2 KB allocated 22 GiB. With the check, no batch allocates more than 64 MiB.

Each stream can use up to 70 MiB. Thus the receiver opens at most `receivers.arrow.max_streams` streams at the same time (default 32, about 2.2 GiB). A new stream over the limit gets the status `RESOURCE_EXHAUSTED`. The metric `otel_swissknife_arrow_streams_refused_total` counts these streams. Set the limit to match the memory of the proxy. `-1` removes the limit.

## OpAMP server

- The OpAMP server is off by default. With `opamp.server.tokens`, an agent must send one of the bearer tokens. The proxy compares the tokens in constant time. Without `opamp.server.tokens`, on an address that is not loopback, the proxy logs a warning. Without `opamp.server.tls`, OpAMP is plaintext.
- A client must send the request headers in 10 seconds (at most 64 KiB). A plain HTTP connection that does not send a request for 90 seconds is closed.
- A WebSocket request from a web page of another site (an `Origin` that is not the host) gets 403.
- The registry keeps for each agent an instance uid of at most 32 bytes, at most 1 MiB of effective config and at most 1000 component health entries. The proxy does not keep the body of a config file after the 1 MiB limit. With the default `max_agents: 1000`, the registry uses at most about 1 GiB.
- A person with UI or API access can send a config to an agent and restart it. Set [UI sign-in](ui-auth.md) before you open the UI on a network. The MCP write tools for OpAMP are not available with `read_only: true`. See [OpAMP agents](opamp.md).

## OpAMP client

- The [OpAMP client](opamp-client.md) is off by default, and only the config file can turn it on. The server can set only a closed list of sections: it cannot change an address, a credential, a TLS setting or the storage.
- The client refuses references such as `${env:NAME}` in a remote config, and it does not follow redirects. The effective config that it reports has its secrets redacted.
- The OpAMP server can change the transforms and filters. Use a server that you trust, with `wss://` or `https://`.

## MCP server

- On a non-loopback address, the MCP server needs `auth.tokens` (at least 16 characters each), `auth.basic` (users with a password), `auth.oauth` (OAuth 2.1 access tokens, see [OAuth](mcp.md#oauth)), or `auth.no_auth: true`.
- With `auth.oauth`, the MCP server checks the signature, issuer, audience, expiry and scopes of each token. It does not send the token of a client to the proxy.
- On a loopback address, the MCP server refuses a `Host` that is not a loopback name (DNS rebinding). On other addresses, `allowed_hosts` keeps only your names. See [DNS rebinding](#dns-rebinding).
- Browser requests from other web pages get 403.
- Each MCP client has the `read` or the `write` role. The MCP server checks the role at each request. A client with the `read` role does not see the write tools and cannot call them. See [Roles of the MCP clients](mcp-roles.md).
- Basic auth compares bcrypt hashes or passwords in constant time. After 10 wrong passwords in one minute, a client address gets 429 until the minute ends.
- `read_only: true` removes the tools that change the proxy, for all roles.
- `tools.allow` and `tools.deny` keep only the tools that an agent needs, for example `deny: [destructive, network]`. See [Choose the tools](mcp.md#choose-the-tools).
- `metrics.auth.tokens` protects the metrics path with its own tokens. By default, the path is open.
- On Main, the tool list shows a tool that changes the other processes only when the user of the MCP server has the right for it. Main checks each call. See [Tools and rights](mcp.md#tools-and-rights).
- The MCP server can use basic auth and mTLS to the proxy. See [MCP server](mcp.md).

## Checks in CI

The `govulncheck` workflow checks the Go code and its dependencies for known vulnerabilities on each pull request and each week. The tests cover the sign-in, the browser guards, the endpoint lock, the redaction and the config file writes.
