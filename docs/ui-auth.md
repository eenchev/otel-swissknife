# UI sign-in

By default, the UI and the API have no sign-in. Use the default only on localhost or on a trusted network.

To open the UI outside localhost, turn on sign-in with `ui.auth`. You can use one or two methods:

- **Basic auth**: a list of users with a password. Use it for scripts, `curl` and small teams.
- **OpenID Connect (OIDC)**: sign-in with an identity provider, for example Google, Microsoft Entra ID, Okta, Keycloak or Dex. Use it for browsers.

When you set the two methods, browsers go to the OIDC sign-in, and the API also accepts basic auth.

`/livez`, `/readyz` and `/leaderz` are always open, because probes and load balancers use them. The metrics path (default `/metrics`) does not use this sign-in: it is open, or it has [its own credentials](self-metrics.md#authentication-of-the-metrics-path) for the scraper. The OTLP receivers are not related to this setting.

**Warning:** Without TLS, basic auth and session cookies are not encrypted. Set `ui.tls`, or put a TLS proxy (for example an ingress) in front of the UI.

The browser guards (DNS rebinding, cross-site requests, security headers) apply also without sign-in. See [security](security.md).

## HTTPS and mTLS

```yaml
ui:
  tls:
    cert_file: /secrets/ui-tls/tls.crt
    key_file: /secrets/ui-tls/tls.key
    client_ca_file: /secrets/ui-tls/ca.crt   # optional: mTLS
    client_cert: require                     # require (default) or optional
```

With `client_ca_file`, clients must show a certificate that this CA signed. With `client_cert: optional`, clients without a certificate can connect, and the sign-in protects the API. The proxy reads a renewed certificate from the files without a restart. See [MCP server](mcp.md#mcp-server-to-the-proxy) for the MCP server as a client.

## Basic auth

```yaml
ui:
  listen: 0.0.0.0:8080
  auth:
    basic:
      users:
        - username: admin
          password: ${OSK_ADMIN_PASSWORD}    # from the environment
        - username: ci
          password_hash: "$2y$10$..."        # bcrypt
```

Each user has a `password` or a `password_hash`, not the two. To make a bcrypt hash, use `htpasswd -nbB user 'password' | cut -d: -f2`.

The browser shows its sign-in dialog. To sign out, close the browser.

After 10 wrong passwords in one minute from one client address, the proxy sends `429 Too Many Requests` with `Retry-After` to that address until the minute ends. Then also the correct password gets 429. Behind an ingress or a TLS proxy, all clients have the address of that proxy, thus a lockout stops all basic sign-ins for one minute. OIDC sessions continue to work.

## OpenID Connect

```yaml
ui:
  auth:
    session_ttl: 12h                       # default 12h
    session_secret: ${OSK_SESSION_SECRET}  # 32 characters or more
    oidc:
      issuer: https://accounts.google.com
      client_id: <client id>
      client_secret: ${OIDC_CLIENT_SECRET}
      redirect_url: https://otel-swissknife.example.com/auth/callback
      allowed_domains: [example.com]
      allowed_emails: [contractor@partner.example]
```

1. In your identity provider, make a web application client.
2. Set its redirect URI to `https://<your host>/auth/callback`.
3. Put the issuer, the client ID, the client secret and the redirect URL in the config.
4. Set `allowed_domains`, `allowed_emails` or the two. A user can sign in only when the provider gives a verified email that is in `allowed_emails`, or when the domain of the email is in `allowed_domains`.

The proxy uses the authorization code flow with PKCE, and it makes sure that the ID token is correct. The default scopes are `openid`, `email` and `profile`. To change them, set `scopes`.

After the sign-in, the proxy keeps the session in a signed cookie for `session_ttl`. The UI shows the email and a **Sign out** link at the top. When the session ends, the UI sends you to the sign-in again.

The proxy gets the provider settings when the first user signs in. Thus, the proxy starts even when the provider is not available.

### Session secret

The proxy signs the session cookies with `session_secret`. If you do not set it, the proxy makes a random secret when it starts. Then, all users must sign in again after a restart. To prevent this, set a fixed secret. To make a secret, use `openssl rand -hex 32`.

## API

| Path | Function |
|---|---|
| `GET /auth/me` | Gives `{"user": ..., "method": "basic" or "oidc"}` for the signed-in user, or 401. |
| `GET /auth/login` | Starts the OIDC sign-in. |
| `GET /auth/callback` | The OIDC redirect URL. |
| `GET /auth/logout` | Removes the session cookie. |

A request to `/api/` without a sign-in gets 401. A page request without a sign-in goes to the OIDC sign-in, if OIDC is on.

The config export (`GET /api/v1/config`) shows `<redacted>` in place of the passwords, the hashes and the secrets. The proxy does not write the `ui` section when it saves the config file.

See [examples/ui-auth](../examples/ui-auth/config.yaml).
