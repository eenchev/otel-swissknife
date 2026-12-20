# Credentials

Do not write credentials in the configuration file. Write a reference to an environment variable or to a file. The proxy reads the value when it loads the file and when it reloads the file (see [Config reload](config-reload.md)).

| Reference | Value |
|---|---|
| `${env:VAR}` or `${VAR}` | The value of the environment variable `VAR`. An empty string if `VAR` is not set. |
| `${file:/path}` | The content of the file, without the line breaks at the end. The proxy does not start when it cannot read the file. A relative path starts at the working directory. |
| `$${...}` | The text `${...}`, without a change. |

You can use a reference in every value of the configuration, also as a part of a value:

```yaml
destinations:
  - name: vendor
    endpoint: https://otlp.vendor.example.com/otlp
    headers:
      authorization: Bearer ${file:/secrets/vendor/token}
      x-api-key: ${env:VENDOR_API_KEY}
    tls:
      ca_file: /secrets/vendor/ca.crt   # TLS settings are paths to files
receivers:
  kafka:
    brokers: [kafka:9093]
    sasl: { mechanism: SCRAM-SHA-512, username: osk, password: "${file:/secrets/kafka/password}" }
ui:
  auth:
    session_secret: ${env:OSK_SESSION_SECRET}
    basic:
      users:
        - { username: admin, password: "${file:/secrets/ui/admin}" }
    oidc:
      issuer: https://accounts.example.com
      client_id: otel-swissknife
      client_secret: ${file:/secrets/oidc/client-secret}
      redirect_url: https://osk.example.com/auth/callback
      allowed_domains: [example.com]
capture:
  storage:
    type: s3
    s3:
      bucket: otel-swissknife
      access_key: ${env:S3_ACCESS_KEY}
      secret_key: ${file:/secrets/s3/secret-key}
```

The proxy expands a reference in a value after it reads the YAML. Thus a value with line breaks, quotes or a `#` (for example a PEM block or a token) does not change the YAML. A reference without quotes inside `{ }` is not valid YAML. For this case only, the proxy expands the references in the text before it reads the YAML. Put quotes around such a reference, as in the examples above.

## Secrets stay hidden

- The UI, the API and the MCP server show `<redacted>` for header values, receiver tokens, passwords, the session secret, the OIDC client secret and the S3 secret key.
- A destination endpoint must not contain credentials: no user name or password, and no query (`?api_key=...`). Put the key in `headers`.
- When the proxy saves the configuration file (Save, or autosave), it keeps the references, such as `${file:/secrets/vendor/token}`. It does not write the values into the file.
- A file that a reference reads is not available in the UI or the API.
- A value that you type in the UI, the API or the MCP server cannot read a variable or a file. When the proxy saves it, it writes `${` as `$${`, so the value stays text after a reload. See [security](security.md#user-input-cannot-read-variables-or-files).

## Kubernetes

The Helm chart can give Secrets to the pod as environment variables (`extraEnv`, `envFrom`) or as files (`mountFiles` at `/secrets/<name>`, `inlineFiles` at `/secrets/files/<name>`). See the chart README, section "Credentials from Secrets".

When a Secret changes, the kubelet updates the mounted file after some time. Then reload the configuration (`SIGHUP` or the reload endpoint), so the proxy reads the new value. An environment variable changes only when the pod restarts.
