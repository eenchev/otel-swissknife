# PII scanner

This document tells how the proxy finds personal data and secrets in the data that it forwards, and how to remove them with one click.

## Purpose

Applications can put personal data (PII) or secrets in attributes and log bodies by mistake: an e-mail address in a span attribute, a card number in a log, or a token in an HTTP header. The backend then keeps this data. The scanner shows which keys have this data, in which services, before it goes far. Then you can add a redact step to the forwarding path.

## How it works

The proxy scans each item on the inspection workers. The scan does not slow down the forwarding. The scanner examines:

- the string attributes of the resource (one time for each request),
- the string attributes of spans, metric data points and log records,
- the string body of log records.

The scanner does not examine values that are shorter than 6 characters. It examines only the first 4096 bytes of a value.

| Kind | Level | What it finds |
|---|---|---|
| `credit_card` | high | 13 to 19 digits that pass the Luhn check |
| `us_ssn` | high | US social security numbers, such as `123-45-6789` |
| `iban` | high | Bank account numbers that pass the mod 97 check |
| `jwt` | high | JSON web tokens (`eyJ...`) |
| `bearer_token` | high | `Bearer <token>` values |
| `api_key` | high | Known key formats: GitHub, GitLab, Slack, Stripe live keys and AWS access key IDs |
| `secret_key` | high | Any value of a key with a name such as `password`, `secret`, `token`, `api_key`, `authorization`, `cookie` or `private_key` |
| `email` | medium | E-mail addresses |
| `ip_address` | low | IPv4 addresses |

The proxy keeps one row for each signal, kind, place and key, with the services and the count. Each signal keeps a maximum of 500 rows. The proxy only counts the findings over this limit. The example of a row is masked: the proxy keeps only the first and the last character. The proxy does not keep the real value.

## UI

Open **Insights** on a signal page and select the **PII** lens. The table shows the kind, the place (`resource`, `span`, `data point`, `log` or `log body`), the key, a masked example, the services and the count. Click **Clear** to forget the rows.

Click **Redact** on a row to add a transform step to [Transforms & filters](transforms-and-filters.md). The step changes the data before the proxy forwards it:

- For `secret_key`, the step sets the value of the key to `***`.
- For other kinds, the step replaces the matching text with `***`, with `replace_pattern`.

The step name is `redact <kind> in <place> <key>`. When a step with this name is already there, the proxy does not add it again. The step applies to the data that arrives after it. To keep the step after a restart, save the config file in **Settings**.

In a distributed setup, **Redact** on Main publishes the step to all ingestors, as the **Transforms** page does ([settings from Main](cluster.md#settings-from-main)): the same editors, check and audit. The page shows which ingestors applied it. The published transforms replace the transforms of the config files. Thus, when no transforms are published yet, Main starts from the transforms of the running ingestors. If they are not the same on all ingestors, or if no ingestor runs, Main changes nothing and returns 409: publish one list of transforms first.

## Configuration

The scanner has no settings. It is always on. A redact step is a usual transform step:

```yaml
processors:
  - name: redact email in span user.email
    type: transform
    signal: traces
    context: span
    statements:
      - 'replace_pattern(span.attributes["user.email"], "[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\\.[A-Za-z0-9-]+)*\\.[A-Za-z]{2,}", "***")'
```

## API

- `GET /api/v1/pii?signal=traces` gives the rows of one signal (without `signal`, of all signals), the number of scanned items, and the number of findings over the row limit.
- `DELETE /api/v1/pii?signal=traces` forgets the rows of one signal. Without `signal`, it forgets all rows.
- `POST /api/v1/pii/redact` with `{"signal", "where", "key", "kind"}` adds the redact step. It gives `{"step", "added", "processors"}`, and on Main also the `revision` of the cluster settings that has the step. An unknown kind or place gives the error 400.

## MCP

The [MCP server](mcp.md) has the read tool `get_pii_findings`, and the write tools `redact_pii` and `reset_pii`.

## Metrics

`otel_swissknife_pii_findings_total{signal, kind}` counts the findings. **Clear** does not reset it. The **PII** row of the [Grafana dashboard](dashboards.md) shows it.
