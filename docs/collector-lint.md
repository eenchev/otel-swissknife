# Collector config lint

The editor of the **Collector** page checks an OpenTelemetry Collector configuration while you type. The editor starts with the config that the proxy makes from its live settings ([Collector config generator](collector-config-generator.md)). Change the text, or replace it with your own config. The editor underlines each problem:

- **Red** (error): the Collector refuses the config, or the config is wrong.
- **Yellow** (warning): the syntax is deprecated or removed, or it is a likely mistake.

The editor colors the YAML, and **Format** formats it; see [Code editors](code-editors.md). Point at an underline to read the message. The list below the editor shows all findings. Click a finding to select its text in the editor. **Regenerate** puts the generated config back. The old `#/lint` address opens the **Collector** page.

## Checks

| Check | Severity |
|---|---|
| The YAML is not valid | error |
| Unknown top-level section (not receivers, processors, exporters, extensions, connectors or service) | error |
| A component id is not `type` or `type/name` | error |
| No `service` section, or no pipelines | error |
| A pipeline id is not `traces`, `metrics`, `logs` or `profiles`, with an optional `/name` | error |
| A pipeline has no receivers or no exporters, or has an unknown key | error |
| A pipeline or `service.extensions` refers to a component that is not defined, or lists it two times | error |
| A component is defined but not used | warning |
| The `otlp` receiver has no protocols | error |
| The `otlp` or `otlphttp` exporter has no endpoint | error |
| An OTTL statement or condition of the `transform` or `filter` processor does not parse (for example an unknown function, a wrong argument or a wrong path) | error |
| `error_mode` is not `ignore`, `silent` or `propagate` | error |
| The `logging`, `jaeger` or `jaeger_thrift` exporter, or the `memory_ballast` extension (removed) | warning |
| `ballast_size_mib` in the `memory_limiter` processor (removed) | warning |
| `service.telemetry.metrics.address` (deprecated: use `readers`) | warning |
| The `include`/`exclude` syntax of the `filter` processor (deprecated: use OTTL conditions) | warning |
| `$VAR` (not expanded: use `${env:VAR}`) | warning |

The linter knows the configuration of only some components. It does not report unknown component types, because the Collector has many components in contrib and custom builds.

To check the config for one Collector release, select a distribution and a version in **Check for**. The linter then also finds components that the release does not have, their stability, and options that the release does not accept. See [Collector compatibility](collector-compatibility.md).

The OTTL check uses the same OTTL parser as the Transforms and filters of the proxy, with the standard functions. A statement without a context (the flat list of the `transform` processor) is correct when it parses in one of the contexts of its signal.

## otelcol validate

The checks above know only some components. A real Collector binary knows all of its components. It finds unknown keys and bad values in every component config. To use it, start the proxy with the path of a Collector binary:

```sh
otel-swissknife --config config.yaml --otelcol-validate /usr/local/bin/otelcol-contrib
```

Then the lint request can also run `otelcol validate` on the config. The findings start with `otelcol validate:`, at the line of the bad key or of its component. The flag `--otelcol-validate-timeout` sets the time limit of one run (default 15s).

Use the same distribution and version as your Collectors. Get a release binary with `tools/get-otelcol.sh`, or use your own build.

Security:

- Only the command-line flag sets the binary. The config file cannot set it, because the UI and the API can change and save the config file.
- The proxy escapes all `${...}` references (`$${...}`), so they stay text. The Collector runs with an empty environment. Thus a config from a request cannot read the files or the variables of the host.
- One run at a time. A second request during a run gives status 409.
- The output is limited to 64 KiB.

In Kubernetes, put the binary in a volume (for example from an init container) and add the flag with `extraArgs` of the Helm chart.

## Transforms editor

The editor of the **Transforms** stage of the **Pipeline** page uses the same underlines. The steps of the **Composer** use them too. The editor checks the text while you type, before you save the step.

| Finding | Severity |
| --- | --- |
| The line does not parse in the selected signal and context | error (red) |
| A filter condition is `true`: the step drops every item | warning (yellow) |
| The line is the same as an earlier line of the step | warning (yellow) |

If the check cannot run, a note under the editor tells why. For example, the recorded demo cannot check new text.

## API

- `POST /api/v1/lint/collector` with `{"config": "<YAML>"}` gives `{"diagnostics": [...]}`. Each diagnostic has `severity` (`error` or `warning`), `message`, `line`, `col`, `end_line` and `end_col`. Lines and columns start at 1. `end_col` is after the last character. The maximum input is 1 MiB. The optional `target` (`{"distribution": "...", "version": "..."}`) adds the release checks of [Collector compatibility](collector-compatibility.md). With `"validate": true`, the proxy also runs `otelcol validate` (see above). Without `--otelcol-validate`, this gives status 400. If the binary does not run, the status is 502. `GET /api/v1/lint/collector/targets` lists the releases, and its `validate` field is `true` when the validate run is available.
- MCP: `lint_collector_config` has the same `validate` argument.
- `POST /api/v1/lint/ottl` with `{"type": "transform"|"filter", "signal": "traces", "context": "span", "exprs": ["..."]}` gives `{"diagnostics": [{"index": 0, "severity": "error", "message": "..."}]}`. The `severity` is `error` or `warning`. An empty `context` tries all contexts of the signal.
