# OpenAPI schema

The proxy describes its REST API in an [OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.0) document. Use it to make an API client, to examine the API in a tool (for example Swagger UI or Postman), or to check the answers in your own tests.

## Get the document

- From a running proxy: `GET /api/v1/openapi.json`. The `info.version` field is the version of the proxy. When `ui.auth` is set, this path needs the same sign-in as the API.
- From the [MCP server](mcp.md): the resource `otel-swissknife://api/openapi.json`, or parts of it with the tool `get_api_schema`.
- From the repository: [`api/openapi.json`](../api/openapi.json). Its `info.version` is `dev`.

```bash
curl -s http://127.0.0.1:8080/api/v1/openapi.json -o openapi.json
```

## Contents

- Each JSON route of `/api/v1` has a summary, its path and query parameters, its request body and its answer. All routes give errors as `{"error": "..."}` (the `Error` schema), with a `4XX` or `5XX` status.
- `security` shows the three ways in: no sign-in (`ui.auth` off), basic auth (`basicAuth`) and the session cookie of a sign-in (`session`, cookie `osk_session`). See [UI authentication](ui-auth.md).
- The schemas are in `components.schemas`, with the name `package.Type`, for example `capture.Record` or `forwarder.Status`.
- The routes that do not answer JSON are also in the document: the capture download, the YAML config export, `/livez`, `/readyz`, `/leaderz`, the metrics path and the reload endpoint. The document shows the metrics path and the reload endpoint with their default values (`/metrics` and `POST /-/reload`).

## How the document stays correct

The proxy makes the document from its own list of routes. Each route names the Go type of its request body, and the handler of the route returns a Go type. The schemas come from these Go types. Thus a change to the API changes the document.

Tests make sure of this:

- `TestOpenAPIUpToDate` fails when `api/openapi.json` is not the document that the code makes.
- `TestOpenAPIDocument` fails when a route is not in the document, has no summary, or when a reference has no schema.
- `TestAnswersMatchOpenAPI` sends traffic through a proxy and validates the real answers of the API against the schemas.
- `TestToolsMatchOpenAPI` fails when a tool of the [MCP server](mcp.md) calls a path that is not in the document.
- `TestEveryAPIOperationHasATool` fails when an operation of the document has no MCP tool and no reason in its `notTools` list.
- The UI's API types, `web/src/lib/api.gen.ts`, are made from the document with [openapi-typescript](https://openapi-ts.dev/). The UI's type files (`web/src/lib/*Types.ts`) take their types from it where the two agree. CI fails when the file is not the build of the document.
- `make openapi-lint` checks the document with the recommended rules of [Redocly](https://redocly.com/docs/cli/). CI runs it.

After you change the API, write the files again (the document and the UI's API types) and commit them:

```bash
make openapi
```
