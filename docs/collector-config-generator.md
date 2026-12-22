# Collector config generator

The generator makes an OpenTelemetry Collector (contrib) config from the live settings of the proxy. Use it when you move from the proxy to a Collector, or when you want a Collector to do the same work as the proxy.

The generator uses the settings as they are now, with the changes that you made in the UI. It does not change the proxy.

## Use the UI

1. Open **Test a Collector** from the ⚙ menu.
2. Open the notes above the editor. Each note tells about a setting that the Collector does not do in the same way.
3. Read the lint findings. The generator checks the config with the [Collector config lint](collector-lint.md).
4. Click **Copy** to get the YAML.

You can change the YAML in the editor. To lint your own config, click **Paste my config**, then paste it. Click **Generate from the live settings** to go back. The editor checks the changed text while you type ([Collector config lint](collector-lint.md)). Click **Regenerate** to get the config again from the live settings.

## Secrets

The config does not contain secret values. The generator writes an environment variable reference in place of each secret:

- Each header value of a destination becomes `${env:<DESTINATION>_<HEADER>}`. For example, the header `api-key` of the destination `vendor` becomes `${env:VENDOR_API_KEY}`.
- The SASL password of the Kafka receiver becomes `${env:KAFKA_RECEIVER_PASSWORD}`.
- The SASL password of a Kafka destination becomes `${env:<DESTINATION>_KAFKA_PASSWORD}`.

Set these variables before you start the Collector. A note lists the variables of the headers.

The Collector expands `${...}` and reads `$$` as `$`. Thus the generator writes each `$` that is not part of these references as `$$`. For example, the group `$1` of an OTTL statement becomes `$$1`.

## How the settings map

| Proxy setting | Collector config |
|---|---|
| `receivers.grpc`, `receivers.http` | `otlp` receiver with the `grpc` and `http` protocols, and the same request size limit |
| `receivers.arrow` | `otelarrow` receiver |
| `receivers.jaeger_compact`, `receivers.jaeger_binary` | `jaeger` receiver with `thrift_compact` and `thrift_binary` |
| `receivers.kafka` | `kafka` receiver with a `topics` list and an encoding for each signal |
| `processors` with `type: transform` | `transform/<name>` processor, `error_mode: ignore`, with the context of the step |
| `processors` with `type: filter` | `filter/<name>` processor, `error_mode: ignore` |
| `sampling.head` | `probabilistic_sampler` processor |
| `sampling.tail` | `tail_sampling` processor with the same policies |
| destination `batch` | `batch/<destination>` processor |
| OTLP/gRPC destination | `otlp/<name>` exporter |
| OTLP/HTTP destination | `otlphttp/<name>` exporter (`encoding: json` for `http/json`) |
| destination with `loadbalance` | `loadbalancing/<name>` exporter with a static or DNS resolver. Routing by trace ID has no `routing_key`: traces then go by trace ID, metrics and logs by service. |
| `type: arrow` destination | `otelarrow/<name>` exporter |
| `type: kafka` destination | `kafka/<name>` exporter |
| `type: blackhole` destination | `nop/<name>` exporter |
| destination `timeout`, `retry`, `queue` | `timeout`, `retry_on_failure`, `sending_queue` of the exporter |

The proxy keeps an item when an OTTL statement or condition fails. The `ignore` error mode of the Collector does the same.

In the `primary` response mode, clients get the answer of the primary destination. Thus the exporter of the primary destination has no sending queue. The other exporters have a queue.

## Pipelines

The generator makes one pipeline for each signal that a destination sends. A pipeline has:

1. The receivers that give the signal.
2. The transforms and filters of the signal, in the order of the proxy.
3. For traces: the head sampling, then the tail sampling.
4. The batch processor, when the destinations batch.
5. The exporters of the destinations that send the signal.

When the destinations of a signal batch in different ways, the generator adds a `forward/<signal>` connector. The first pipeline sends to the connector. Then one pipeline for each destination has its own batch processor and exporter, for example `traces/vendor`.

The `profiles` pipeline needs a feature gate. Start the Collector with `--feature-gates=service.profilesSupport`.

When no destination is enabled, all pipelines send to the `debug` exporter.

The configs of all examples in `examples/` pass `otelcol-contrib validate` of Collector contrib 0.167.0. Other Collector versions can have other settings. Run `otelcol-contrib validate --config=<file>` before you use the config.

## Notes

Some settings have no Collector equivalent. The generator does not put them in the config. It gives a note for each:

- Disabled destinations and disabled processor steps.
- The TLS, bearer token and CORS settings of the receivers. Without them, each client can send to the Collector. Add `tls` and `cors` to the receiver, and `auth` with the `bearertokenauth` extension.
- Fault injection.
- Captures, stats, checks and the detectors.
- `forward_headers`. Use the `headers_setter` extension, and set `include_metadata: true` on the receiver.
- The byte limit of a batch. The batch processor has no byte limit.
- Round robin load balancing. The `loadbalancing` exporter routes by trace ID.
- A filter step in the `resource` or `scope` context. The filter processor has no such context.
- The protocol bridges on the OTLP/HTTP port (Zipkin, Jaeger Thrift/HTTP, Prometheus remote write). Add the `zipkin`, `jaeger` and `prometheusremotewrite` receivers on their own ports if clients send these formats.
- The head sampler. The `probabilistic_sampler` keeps the same percentage of traces, but it can keep other traces than the proxy.

In the API and MCP answer, the notes are comments at the top of the YAML, and also a list. The UI shows the list above the editor and takes the comments away from the editor. Destinations with the same note share one line, for example `Destinations "backend", "vendor": fault injection.` The API and the MCP tool also give the notes as a list.

## API

`GET /api/v1/collector-config` gives the config:

```json
{
  "yaml": "receivers:\n  otlp:\n ...",
  "notes": ["Destination \"vendor\": sends headers. Set the environment variables ${env:VENDOR_API_KEY}."],
  "diagnostics": [{"severity": "warning", "message": "...", "line": 12, "col": 3, "end_line": 12, "end_col": 9}]
}
```

On Main, `?instance=<ingestor_id>` selects the ingestor (default: the first running ingestor).

The MCP tool `get_collector_config` gives the same answer. See [MCP server](mcp.md).

## Limits

- The generator does not copy the settings of the proxy itself: the UI, the captures, the storage, the self-telemetry and OpAMP.
- The generator does not know the version of your Collector. Some keys can be different in old or new versions. Check the config with your Collector before you use it in production (`otelcol-contrib validate --config=<file>`).
