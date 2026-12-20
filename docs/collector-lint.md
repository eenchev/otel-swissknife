# Collector config lint

The editor of the **Test a Collector** page checks an OpenTelemetry Collector configuration while you type. The editor starts with the config that the proxy makes from its live settings ([Collector config generator](collector-config-generator.md)). Change the text, or replace it with your own config. The editor underlines each problem:

- **Red** (error): the Collector refuses the config, or the config is wrong.
- **Yellow** (warning): the syntax is deprecated or removed, or it is a likely mistake.

The editor colors the YAML, and **Format** formats it; see [Code editors](code-editors.md). Point at an underline to read the message. The list below the editor shows all findings. Click a finding to select its text in the editor. **Regenerate** puts the generated config back.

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

The linter does not report unknown component types, because the Collector has many components in contrib and custom builds.

## Field schema

The linter also checks the keys and values of each component config against the field schema of the newest Collector release (the `version` of `internal/lint/catalog/schema/schema.json`). The schema has about 240 components of core and contrib. These findings are warnings, and their message ends with the release, for example `(Collector 0.167.0)`:

| Finding | Example |
|---|---|
| Unknown key, with the nearest known key | `otlp: protocols: unknown key "htttp": did you mean "http"?` |
| Wrong type: the Collector does not change a string to a number or a boolean, or a number to a string | `include_metadata: "true"`, `endpoint: 4317` |
| A mapping or a list in the wrong place | `tls: [a]` |
| A duration that does not parse | `timeout: soon` |
| A value that is not in the list of permitted values | |

Values with `${...}` references are not checked, because their type is known only after expansion. A key path such as `traces::datasource` is the key `datasource` in `traces`.

The schema comes from the `config.schema.yaml` files that the Collector build tool (mdatagen) writes next to each component. The proxy does not build or import the Collector. Some parts of the schema are not complete, so the check is careful:

- A component without a schema file is not checked.
- If the Go code of a package reads its config itself (an `Unmarshal` method), other keys and other shapes are permitted there.
- The metric and resource attribute settings (`metrics:`, `resource_attributes:`) permit other keys.
- A value of a custom Go type is not checked, except durations.

An older Collector can have other keys. To check for one release, use **Check for** ([Collector compatibility](collector-compatibility.md)) or `otelcol validate` (below).

The [`otelcol-update`](collector-compatibility.md#update-policy) workflow updates the schema for each new Collector release. To update it by hand, put the release first in `tools/otelcol-versions.txt` and run `make schema`. The command clones the core and contrib sources of that release into `bin/schema` with `git`, and writes `internal/lint/catalog/schema/schema.json`. Then run `go test ./internal/lint/`.

To check the config for one Collector release, select a distribution and a version in **Check for**. The linter then also finds components that the release does not have, their stability, and options that the release does not accept. See [Collector compatibility](collector-compatibility.md).

The OTTL check uses the same OTTL parser as the Transforms and filters of the proxy, with the standard functions. A statement without a context (the flat list of the `transform` processor) is correct when it parses in one of the contexts of its signal.

## otelcol validate

The checks above know only some components. A real Collector binary knows all of its components. It finds unknown keys and bad values in every component config. To use it, start the proxy with the path of a Collector binary:

```sh
otel-swissknife --config config.yaml --otelcol-validate /usr/local/bin/otelcol-contrib
```

Then the lint request can also run `otelcol validate` on the config. On the **Test a Collector** page, select **Validate with otelcol** in the row of **Format**. The box shows only when the proxy has the flag. The browser keeps the choice. A note under the editor shows the binary: its distribution, version and path. You cannot change the binary in the UI.

At startup, the proxy runs `components` of the binary. If the output does not name a Collector build with receivers and exporters, the proxy logs an error and stops (exit code 1). `GET /api/v1/lint/collector/targets` gives the binary in `validator` (`path`, `command`, `description`, `version`, `components`). The findings start with `otelcol validate:`, at the line of the bad key or of its component. The flag `--otelcol-validate-timeout` sets the time limit of one run (default 15s).

Use the same distribution and version as your Collectors. Get a release binary with `tools/get-otelcol.sh`, or use your own build.

Security:

- Only the command-line flag sets the binary. The config file cannot set it, because the UI and the API can change and save the config file.
- The proxy escapes all `${...}` references (`$${...}`), so they stay text. The Collector runs with an empty environment. Thus a config from a request cannot read the files or the variables of the host.
- One run at a time. A second request during a run gives status 409.
- The output is limited to 64 KiB.

In Kubernetes, put the binary in a volume (an image volume, or an `emptyDir` that an init container fills) and add the flag with `extraArgs` of the Helm chart. The chart README has an example.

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
