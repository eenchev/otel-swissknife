# Schema and semantic-convention checks

The proxy examines each item that goes through it. It shows the problems that it finds in the **Checks** lens of **Insights** on each signal page. You can also get the problems with `GET /api/v1/checks?signal=traces` and clear them with `DELETE /api/v1/checks?signal=traces`. Without `signal`, the calls apply to all signals, and each row has its `signal`. The checks run on the inspection workers, not on the forwarding path. They do not change the data.

| Check | Level | Problem that it finds |
|---|---|---|
| missing service.name | error | A resource without `service.name`, or with an empty value. Backends show this data as `unknown_service`. |
| wrong type | error | A well-known semantic-convention attribute with an incorrect value type. For example, `http.response.status_code` sent as a string. |
| invalid metric name | error | A metric name that does not obey the instrument name syntax: a letter, then a maximum of 254 letters, digits, `_ . - /`. |
| invalid id | error | A trace ID or span ID of a span that has an incorrect length or is all zeros. For a log, the check applies only when the log has trace context. |
| deprecated name | warning | An attribute that the semantic conventions renamed, for example `http.method`. The check shows the new name, `http.request.method`. |
| non-standard name | warning | An attribute key that is not lower case, separated by dots and in snake_case. For example, `userId`. |

Each different problem (check, location, attribute name, detail) is one row. The row shows a count, a maximum of five services that sent the problem, the last item with the problem, and the time when the proxy last saw it. Each signal keeps a maximum of 500 different problems. The proxy only counts more problems.

To check the rules of your own services, for example in CI, use [telemetry contracts](contracts.md).

The **Checks** lens also shows data that is over the limits of your backend, with the level **limit**. See [Backend limits](limits.md). These limits include high cardinality: metrics with too many series, and attributes with too many values ([Cardinality limits](limits.md#cardinality-limits)).

The type table and the rename table contain the most used stable attributes (resource, HTTP, URL, network, database, RPC, messaging, exceptions, code). They do not contain the full semantic-convention registry. The proxy examines only the name of an attribute that is not in the tables. The tables are in `internal/checks/rules.go`.
