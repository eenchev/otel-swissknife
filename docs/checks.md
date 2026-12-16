# Schema and semantic-convention checks

The proxy checks every item that passes and lists the problems it finds in each signal page's **Checks** tab. You can also get them from `GET /api/v1/checks/{signal}` and clear them with `DELETE /api/v1/checks/{signal}`. The checks run on the inspection workers, off the forwarding path, and change nothing in the data.

| Check | Level | What it flags |
|---|---|---|
| missing service.name | error | a resource without `service.name`, or with it empty; backends show such data as `unknown_service` |
| wrong type | error | a well-known semantic-convention attribute with the wrong value type, e.g. `http.response.status_code` sent as a string |
| invalid metric name | error | a metric name that breaks the instrument name syntax (a letter, then up to 254 letters, digits, `_ . - /`) |
| invalid id | error | a span's trace or span id that is the wrong length or all zeros; a log's, when it has trace context at all |
| deprecated name | warning | an attribute renamed by the semantic conventions, e.g. `http.method`, with its replacement `http.request.method` |
| non-standard name | warning | an attribute key that is not lower case, dot-separated and snake_case, e.g. `userId` |

Each distinct problem (check, where it was seen, attribute name, detail) is one row, with a count, up to five services that sent it, the last item that had it, and when it was last seen. Each signal keeps up to 500 distinct problems; any further ones are only counted.

The type and rename tables cover the most used stable attributes (resource, HTTP, URL, network, database, RPC, messaging, exceptions, code), not the whole semantic-convention registry. An attribute that is not in them is checked only for naming. The tables are in `internal/checks/rules.go`.
