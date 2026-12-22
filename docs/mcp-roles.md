# Roles of the MCP clients

Each client of the [MCP server](mcp.md) has one of two roles:

| Role | Tools |
|---|---|
| `read` | The tools of the group `read` (see [Choose the tools](mcp.md#choose-the-tools)). They do not change the proxy. |
| `write` | All tools. |

The MCP server checks the role at each request. A client with the `read` role does not see the write tools in `tools/list`. When it calls one, the answer is an error and the proxy gets no request.

`read_only`, `tools.allow` and `tools.deny` select the tools of the server for all roles. A role cannot add a tool that they remove. On Main, a change of the settings also needs [an editor](cluster.md#settings-from-main): the user of `proxy.username`.

You can use one or more of these methods at the same time:

| Method | Use it for | Where the role is |
|---|---|---|
| Bearer tokens (`auth.tokens`) | Scripts and CI | In the config, for each token |
| Basic auth (`auth.basic`) | A small, fixed list of users | In the config, for each user |
| OAuth (`auth.oauth`) | People and agents of a company, also with SAML | A claim of the token: groups, roles or scopes |

With `auth.no_auth`, with only mTLS, on a loopback address without sign-in, and with stdio, each client has the `write` role. Use `read_only: true` to change this.

## Bearer tokens

```yaml
auth:
  tokens:
    - { name: ci, role: read, token: "${env:MCP_TOKEN_CI}" }
    - { name: ops, role: write, token: "${file:/secrets/mcp/ops-token}" }
    - ${file:/secrets/mcp/token}      # no role: write
```

`name` shows in the [audit](#audit). A token without a role has the `write` role, so that a config of an older version continues to work.

## Basic auth

```yaml
auth:
  basic:
    users:
      - { username: ann, role: read, password: "${file:/secrets/mcp/ann}" }
      - { username: bob, role: write, password_hash: "$2y$10$..." }   # bcrypt
```

Each user has a `role`, and a `password` or a `password_hash`. To make a hash, use `htpasswd -nbB bob 'password' | cut -d: -f2`.

An MCP client sends the header `Authorization: Basic <base64 of "user:password">`. To make the value, use `printf 'ann:password' | base64`. Many MCP clients can send a fixed header:

```json
{
  "mcpServers": {
    "otel-swissknife": {
      "type": "http",
      "url": "https://mcp.example.com/mcp",
      "headers": { "Authorization": "Basic YW5uOnBhc3N3b3Jk" }
    }
  }
}
```

**Warning:** Base64 is not encryption. Each request contains the password. Set `tls`, or put a TLS proxy (for example an ingress) in front of the MCP server.

After 10 wrong passwords in one minute from one client address, the MCP server sends `429 Too Many Requests` to basic auth from that address until the minute ends. Behind an ingress, all clients have the address of the ingress. Tokens and OAuth continue to work.

## OAuth roles

First set up [OAuth](mcp.md#oauth). Then tell which values of a claim give a role:

```yaml
auth:
  oauth:
    issuer: https://idp.example.com/realms/otel
    resource: https://mcp.example.com/mcp
    roles:
      claim: groups
      read: [otel-viewers]
      write: [otel-admins]
    user_claim: email
```

- `claim` is a list, or a text with spaces between the values. An empty `claim` uses the scopes (`scope` or `scp`). The name can have dots: `realm_access.roles` is the list `roles` in the object `realm_access`. A claim with exactly this name has priority, for example `https://example.com/roles`.
- A value must be equal to a value of the token. When a token has values of the two roles, the role is `write`.
- A token that has no value of `read` or `write` gets 403.
- Without `roles`, every valid token has the `write` role.
- When the scopes give the role, the MCP server also shows these scopes in its metadata, so that the client asks for them. The authorization server must give the write scope only to the correct users.
- `user_claim` is the name for the audit. Use a claim that users cannot change. The default is `sub`.

The token must be a JWT, and its `aud` must contain `audience` (default: `resource`). These are usual settings of identity providers:

| Provider | `claim` | What to set at the provider |
|---|---|---|
| Keycloak | `realm_access.roles` | Realm roles, and an audience mapper on the client. For groups: a group membership mapper with the claim `groups`. |
| Microsoft Entra ID | `roles` | App roles of the app registration, assigned to groups. Set the access token version to 2, and `audience` to the client ID. Do not use `groups`: Entra ID leaves it out for users with many groups. |
| Okta | `groups` | A custom authorization server with a `groups` claim in the access token and the audience of the MCP server. |
| Auth0 | `permissions`, or `https://<your name>/roles` | An API with RBAC and "Add Permissions in the Access Token", or an Action that adds the claim. |

We test Keycloak with a real server (see [SAML](#saml)). The unit tests cover the claim formats of the other providers, but not the providers.

## SAML

MCP clients sign in with OAuth. The [MCP specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization) has no SAML sign-in. To use the SAML login of your company, let an identity provider do the SAML part:

```
MCP client --1. sign in--> authorization server --2. SAML--> company login
     |                      (Keycloak, Okta, Entra ID, ...)
     +------3. OAuth token with the groups of the user------> MCP server
```

1. The MCP client opens the browser at the authorization server.
2. The authorization server sends the user to the SAML login. It checks the signed SAML answer and reads the groups of the user from it.
3. The authorization server gives the client an OAuth token. The MCP server gets the role from it, as in [OAuth roles](#oauth-roles).

The MCP server does not read SAML messages. Thus it has no SAML certificate and no SAML metadata.

If your company login supports OAuth also (Okta and Entra ID do), use it directly as the authorization server. If it supports only SAML, put Keycloak between them:

1. In Keycloak, add an identity provider of the type SAML v2.0 with the metadata URL of your company login. Turn on **Validate Signatures** and **Want Assertions signed**.
2. In your company login, add Keycloak as a SAML application (service provider), and send the groups as an attribute.
3. In Keycloak, add an **SAML Attribute to Role** mapper for each group.
4. Add a public client for the MCP clients, with PKCE, their redirect URIs and an audience mapper with the URL of the MCP endpoint.

Do not use the SAML connector of Dex. Its [documentation](https://dexidp.io/docs/connectors/saml/) tells that nobody maintains it and that it is probably not secure.

The example [`examples/mcp/saml-keycloak`](../examples/mcp/saml-keycloak/compose.yaml) has all these steps, with a second Keycloak realm as the company login. It is for tests only:

```bash
docker compose -f examples/mcp/saml-keycloak/compose.yaml up -d
python3 examples/mcp/saml-keycloak/try.py
```

`try.py` signs in as three users over SAML, lists the tools and calls a write tool:

```
alice: role write, 103 tools
bob: role read, 62 tools
carol: role none, 0 tools
```

## Audit

The MCP server writes a log line for each successful call of a write tool, with the tool and the client: `token:<name>` (or the position of a token without a name), `basic:<user>` or `oauth:<user>`.

It also sends the client to the proxy, in the header `Otel-Swissknife-Caller`. On Main, the audit of the settings and of the commands then shows the two, for example `basic:mcp for oauth:alice@example.com`.

The part before `for` is the user that signed in to Main. Only this user has rights on Main: the editor lists do not use the part after `for`. A program with an account on Main can write any name there, thus trust it only as much as the account.
