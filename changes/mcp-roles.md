## app

### What changed for you

- The MCP server gives each client a role, `read` or `write`. Your present
  tokens and OAuth clients keep the `write` role, thus nothing changes until
  you set roles ([docs/mcp-roles.md](docs/mcp-roles.md)).
- On Main, the audit of a change through the MCP server also shows the MCP
  client, for example `basic:mcp for token:ci`. The editor lists do not
  change.

### New

- MCP roles: a client with the `read` role does not see the tools that change
  the proxy, and cannot call them. Set the role on each token of
  `auth.tokens`, on each user of `auth.basic`, or with a claim of the OAuth
  token (`auth.oauth.roles`: groups, roles or scopes).
- MCP basic auth: `auth.basic.users` is a list of users with a password or a
  bcrypt hash, and a role.
- SAML sign-in for the MCP server through an identity provider, with a full
  Keycloak example in `examples/mcp/saml-keycloak`
  ([docs/mcp-roles.md](docs/mcp-roles.md#saml)).
- The MCP server logs each change with the tool and the client.

## chart

### What changed for you

- The MCP config of the chart now has a role for each token. An older image
  in `mcp.image.tag` cannot read it.

### New

- `mcp.tokensSecret.readKeys`, `mcp.basicAuth`, `mcp.oauth.roles` and
  `mcp.oauth.userClaim` set the roles of the MCP clients.
