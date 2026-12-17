# Capture bundles

A capture bundle is one JSON file with the items of a capture. Attach it to a bug report. Another otel-swissknife imports the file and shows the items again.

## Contents of a bundle

| Field | Contents |
|---|---|
| `format`, `version` | `otel-swissknife-bundle` and the version of the file format (1) |
| `created`, `from` | When the proxy made the bundle, and the version of otel-swissknife |
| `redaction` | `enabled`, the extra `keys` and the number of `masked` values |
| `capture` | The filter of the capture: signal, match rules, sampling, limits |
| `counts` | The matched, stored and skipped counts of the capture, and when it started |
| `stats` | The items, the errors and the requests, the first and the last capture time, and the item counts by service, by type and by request status |
| `items` | The items, newest first. Each item has its OTLP data and its request record, with the answer of each destination. |

## Redaction

The proxy masks sensitive values by default. A masked value is `***`.

- The value of an attribute or a header with a secret key, for example `db.password`, `api_key` or `authorization`, is masked.
- In all other strings, the proxy masks what the [PII scanner](pii.md) finds: e-mail addresses, card numbers, US SSNs, IBANs, JWTs, bearer tokens, API keys and IP addresses. These strings include attribute values, log bodies, span names, status messages, the string table of profiles, the client address and the user agent.
- The values in the match rules of the filter are also scanned.
- A capture filter rule on an attribute with a secret key, or a key in `keys` (for example `attributes.db.password`), has its values masked.
- Add more keys to mask with `keys`, for example `keys=user.id,client.address`.
- The proxy does not change the live capture. It masks a copy.

The redaction cannot find all personal data. Examine a bundle before you send it to other persons.

In profiles, an attribute key is in the string table. Thus the proxy does not mask profile attributes by key. It masks them only by value.

## Export

- In the UI, open a capture or the live tail and click **Export bundle**.
- API: `GET /api/v1/captures/{id}/bundle`. Query parameters:
  - `redact=false` keeps all values. The default is to mask.
  - `keys=a,b` gives more attribute keys to mask.
  - `limit=N` keeps only the newest N items.
  - `download=1` sends the file as an attachment.
- MCP: the tool `get_capture_bundle` has the same arguments.

## Import

- In the UI, on the page of a signal, click **Import bundle** and select the file. The UI opens the new capture on the page of its signal.
- API: `POST /api/v1/captures/import` with the bundle as the body (at most 64 MiB and 1,000,000 items). The answer has the new capture and the `stats` of the bundle.
- MCP: the write tool `import_capture_bundle`.

The new capture is paused. Its name starts with `Imported:`. The capture header shows when the bundle was made, the version of otel-swissknife that made it, and the number of masked values. The items get new sequence numbers. All capture functions work on the items: search, the item detail, the trace view, edit and resend, and replay.

A bundle of a newer file format, of an unknown signal, or with an item that has no OTLP data, is refused.

## Example

[examples/bundles/bundle.sh](../examples/bundles/bundle.sh) exports the live tail of traces with extra keys to mask, and imports the file into another proxy.
