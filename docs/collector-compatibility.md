# Collector compatibility

The Collector config lint ([Collector config lint](collector-lint.md)) can check a config for one Collector release. Choose the distribution and the version, and the linter tells you if that release can run the config. The check uses a catalog of component metadata in the repository. It does not run or download a Collector binary.

## Use it

On the **Collector** page, find **Check for** above the editor.

1. Select a distribution, for example `otelcol-contrib`.
2. Select a version. The first version in the list is the latest one in the catalog.
3. Read the findings below the editor. Each target finding starts with the distribution and the version, for example `otelcol-contrib 0.162.0:`.

Select **Any Collector** to stop the target check. The browser keeps your choice for the next visit.

The API and the MCP server do the same check:

- `GET /api/v1/lint/collector/targets` gives `{"distributions": [{"name": "otelcol", "versions": ["0.167.0", ...]}]}`. The versions are newest first.
- `POST /api/v1/lint/collector` with `{"config": "<YAML>", "target": {"distribution": "otelcol-contrib", "version": "0.167.0"}}` gives the usual findings plus the target findings. An unknown distribution or version gives status 400.
- The MCP tool `list_collector_targets` lists the releases. The MCP tool `lint_collector_config` takes the optional `target` argument.

## Checks

| Finding | Severity |
|---|---|
| The component is not in the distribution. The message names the distributions that have it. | error |
| The component was added after the target version. The message names the first version with it. | error |
| The component was removed before the target version. The message names the last version with it. | error |
| The component type is an old name, for example `otlphttp` for `otlp_http` or `filelog` for `file_log`. | warning |
| A receiver, processor or exporter does not support the signal of a pipeline that uses it. Profiles pipelines are not checked. | error |
| The component is Deprecated or Unmaintained in the target version. | warning |
| The target version does not accept a config key, for example `memory_limiter.ballast_size_mib`. | error |
| The component is not in any catalog distribution (a custom build?). | warning |

The stability levels are those that `otelcol components` shows: Development, Alpha, Beta, Stable, Deprecated and Unmaintained.

## Coverage

The catalog has these distributions of the [OpenTelemetry Collector releases](https://github.com/open-telemetry/opentelemetry-collector-releases):

| Distribution | Contents |
|---|---|
| `otelcol` | The core distribution. |
| `otelcol-contrib` | Core plus the contrib components. |
| `otelcol-k8s` | The components for Kubernetes. |
| `otelcol-otlp` | Only the OTLP receiver and exporters. |

For each distribution, the catalog has the latest release and up to 10 releases before it. The window is now 0.157.0 to 0.167.0. Release 0.163.0 has no release archives, so the catalog has 0.163.2 in its place. A test makes sure that each catalog has 2 to 11 versions in order.

## How the catalog works

- `internal/lint/catalog/DISTRIBUTION.json` has, for each component, the version ranges that have it and the stability per signal in each range. The proxy embeds these files.
- `internal/lint/catalog/changes.yaml` has the config keys that a version removed or deprecated. The command `otelcol components` does not show config keys, so this file is written by hand. Before you add an entry, make sure that `otelcol validate` of the catalog versions refuses or warns about the key.
- `tools/catalog/fetch.sh DIR VERSION...` downloads the linux/amd64 archives of each distribution and writes the `otelcol components` output to `DIR/DISTRIBUTION-VERSION.yaml`.
- `go run ./tools/catalog -in DIR -out internal/lint/catalog` makes the JSON files from these outputs.

## Update policy

Update the catalog when a new Collector release comes out:

1. Set `CATALOG_VERSIONS` to the new release and the 10 releases before it.
2. Run `make catalog CATALOG_VERSIONS="0.168.0 0.167.0 ..."`. The command keeps the downloads in `bin/catalog`.
3. Run `go test ./internal/lint/`.
4. Add the config key changes of the new release to `changes.yaml`, if there are some. Read the release notes for "breaking changes".
5. Update the window in this document and open a pull request.

A release with no archive is skipped. Use its newest patch release in its place.

## Limits

- The catalog has only the components of the four distributions. A custom build ([OCB](https://opentelemetry.io/docs/collector/custom-collector/)) can have other components. The linter shows them as warnings, not errors.
- The target check finds only the removed keys in `changes.yaml`. The field schema of the newest release ([Collector config lint](collector-lint.md#field-schema)) finds unknown keys and wrong types of each component.
- Versions before the window are not known. Use a newer target, or test with `otelcol validate` of that version.
- The catalog comes from linux/amd64 builds. The other platforms have the same components.
- The OpAMP remote config editor does not use the target check. Its lint must match the check that the proxy does before it sends a config.
