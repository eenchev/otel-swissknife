# Telemetry contracts

A telemetry contract is a file with rules that your telemetry must obey. For example: "each HTTP server span has `http.request.method`" or "`http.route` has a maximum of 50 values". Keep the contract in source control, next to the code of the service. Check it in CI with the `contract check` command, or check a live capture with the API.

The [checks](checks.md) find general problems in all data. A contract states the rules of your own services.

## Contract file

A contract is YAML or JSON. [examples/contracts/checkout.yaml](../examples/contracts/checkout.yaml) is a full example.

```yaml
version: 1
name: checkout
rules:
  - name: HTTP server spans
    signal: traces
    when:
      - {field: kind, op: eq, value: server}
    require: [attributes.http.route, attributes.http.response.status_code]
    forbid: [attributes.http.method]
    types:
      attributes.http.response.status_code: int
    expect:
      - {field: name, op: regex, value: "^[A-Z]+ /"}
    cardinality:
      - {field: attributes.http.route, max: 50}
```

| Key | Function |
|---|---|
| `version` | The version of the file format. Use 1. |
| `name` | The name of the contract in the results. The default is the file name. |
| `include` | Optional contract files whose rules come first, such as a shared rule pack. See [Rule packs](#rule-packs). |
| `rules` | The rules. Each rule checks the items of one signal. |

### Rule packs

A rule pack is a contract file with rules that many services share. A contract adds the rules of a pack with `include`:

```yaml
version: 1
name: cart
include: [packs/http-server.yaml]
rules:
  - name: checkout spans exist
    signal: traces
    min_items: 1
```

- A path in `include` is relative to the file that includes it.
- The rules of the included files come first, in the order of `include`. The own rules come last.
- An included file can include other files, to a maximum of 8 levels.
- All rule names must be different, also across files.
- Registry paths in an included file are relative to that file.
- Only a contract file can include. The API and the UI refuse `include`, because they do not read files.

[examples/contracts/cart.yaml](../examples/contracts/cart.yaml) includes [examples/contracts/packs/http-server.yaml](../examples/contracts/packs/http-server.yaml).

### Rule keys

| Key | Function |
|---|---|
| `name` | The name of the rule. Each rule must have a different name. |
| `description` | Optional text that tells why the rule is necessary. |
| `signal` | `traces`, `metrics`, `logs` or `profiles`. |
| `severity` | `error` (the default) or `warning`. A failed warning rule does not fail the contract, except with `-strict`. |
| `when` | [Capture filter rules](capture.md) that select the items to check. All rules must match. Empty: all items of the signal. |
| `require` | Fields that each item must have, for example `resource.service.name` or `attributes.http.route`. |
| `forbid` | Fields that an item must not have, for example a deprecated attribute or personal data. |
| `types` | The value type of attribute fields: `string`, `int`, `double`, `bool`, `array`, `map` or `bytes`. An item without the attribute passes. Use `require` for that. |
| `allow` | The attribute keys that items can have, as glob patterns, for example `attributes.http.*`. Other keys of the same group are violations. The groups are `resource.`, `scope.attributes.` and `attributes.`. The rule checks only the groups that have a pattern. |
| `expect` | Capture filter rules that each item must match, for example a name pattern, a metric type or a unit. |
| `cardinality` | Limits of distinct values: `{field, max, per}`. The field `series` counts the different sets of resource and item attributes. With `per`, the rule counts for each value of that field, for example `per: metric.name`. |
| `min_items` | The minimum number of items that `when` must select. Use it to make sure that a service sends data. |
| `registry` | Check the items against a Weaver registry of semantic conventions: `{path, paths, strict}`. See [Semantic convention registry](#semantic-convention-registry). |

The fields are the fields of the capture filters: `resource.<key>`, `scope.attributes.<key>`, `attributes.<key>` and the fields of each signal, for example `name`, `kind`, `status.code`, `metric.type`, `metric.unit` or `severity`. `GET /api/v1/meta/{signal}` gives the list.

### Structured logs

The filter operator `json` matches a body that is a JSON object or array. Use it in `expect` to make sure that all logs are JSON. Use `severity: warning` to get a warning, not a failure:

```yaml
  - name: log bodies are JSON
    signal: logs
    severity: warning
    expect:
      - {field: body, op: json}
```

A log record with a plain text body is a violation. A map body is JSON. The MCP tool `check_contract` gives the same result. Thus an assistant can find the services that do not send JSON logs.

### Results

Each rule gets a status:

- **pass**: The rule found no violation.
- **fail**: The rule found one or more violations.
- **skip**: The input has no items of the signal of the rule, and `min_items` is 0.

A result shows the number of items that the rule checked, the number of items that failed and the number of violations. It also shows the problems of the rule: one row for each check and field, with the count and the first violation as an example. A rule shows a maximum of 20 problems. The example has the problem, the item name, the service, the trace ID and the file or capture. An item from a capture also has its sequence number.

The contract fails when an `error` rule fails.

With a [baseline](contracts-ci.md#baseline), `known` counts the violations that the baseline has. They do not fail the rule.

## Semantic convention registry

A rule with `registry` checks the items against a [Weaver](https://github.com/open-telemetry/weaver) registry. A registry is a directory of YAML files that define attributes, metrics, events and spans. The OpenTelemetry semantic conventions are such a registry. Your team can also write its own registry.

```yaml
rules:
  - name: metrics follow the registry
    signal: metrics
    registry:
      paths: [./registry, ./semantic-conventions/model]
      strict: false
```

The rule reads all `.yaml` and `.yml` files below the paths. A relative path starts at the directory of the contract file. The rule reads the two Weaver formats: files with `groups:` and files with `file_format: definition/2`. It resolves `extends`, `ref` and `ref_group` in the registry.

The rule finds these problems:

| Check | Problem |
|---|---|
| `deprecated` | The item uses a deprecated attribute. The detail tells the replacement, if the registry has one. |
| `type` | The value type of an attribute is not the type in the registry. |
| `enum` | With `strict`, the value is not a member of a closed enum. |
| `unknown` | With `strict`, the registry does not define the attribute. |
| `instrument` | The metric type is not the instrument of the registry metric, for example a gauge for a counter. |
| `unit` | The metric unit is not the unit of the registry metric. |
| `require` | The item does not have an attribute that the registry metric, event or span requires. |
| `recommended` | With `recommended`, the item does not have an attribute that the registry metric, event or span recommends. |
| `kind` | With `span`, the span kind is not the kind of the registry span. |

The rule checks the resource, scope and item attributes. It checks metrics by name, log records by `event_name` and span events by name. Use `when` to check only some items. Use `severity: warning` for `strict` while you add the missing definitions.

To use the OpenTelemetry semantic conventions, get the model:

```sh
git clone --depth 1 https://github.com/open-telemetry/semantic-conventions
```

Then add `semantic-conventions/model` to `paths`.

| Key of `registry` | Function |
|---|---|
| `path`, `paths` | The registry directories or files. |
| `strict` | Also report attributes that the registry does not define, and values that are not members of a closed enum. |
| `recommended` | Also report missing attributes with the requirement level `recommended`. The default reports only `required`. |
| `span` | Check each span of the rule against this span definition of the registry: its kind and its attributes. See [Span definitions](#span-definitions). |

### Span definitions

A registry span is a span group (`type: span`, such as `span.http.client.request`) or a span type of `definition/2` (such as `http.client`). A span name does not tell which definition applies. Thus a rule selects the spans with `when` and names the definition with `span`:

```yaml
  - name: HTTP client spans
    signal: traces
    when:
      - {field: kind, op: eq, value: client}
      - {field: attributes.http.request.method, op: exists}
    registry:
      paths: [./semantic-conventions/model]
      span: http.client.request
      recommended: true
    severity: warning
```

The `span.` prefix of a span group is optional. The rule also reads `extends` of span groups and `span_refinements` of `definition/2`. If the registry does not have the span, the contract does not load, and the error names some spans of the registry.

### Dependencies and imports

A registry directory can have a manifest: `manifest.yaml`, or `registry_manifest.yaml` of older Weaver versions. The rule loads each dependency in `dependencies` before the registry. The registry wins when both define the same item. A dependency can have dependencies too, to a maximum of 10 levels.

- A local `registry_path` is relative to the manifest, or to the working directory as in Weaver.
- A remote `registry_path`, or a dependency with only an archive `schema_url`, needs `-registry-download`. See [Remote registries](#remote-registries).
- The attributes and attribute groups of a dependency are always available to references.
- The metrics, events and spans of a dependency apply only when `imports` names them, as in Weaver. `imports` takes wildcards such as `http.server.*`.

### Remote registries

With the `-registry-download` flag, `contract check` and `contract run` download remote registries. A remote registry is a Weaver reference in `path`, `paths` or `registry_path`:

| Reference | Download |
|---|---|
| `https://host/registry.tar.gz[model]`, `.zip` | The archive. `[model]` is the folder in the archive. |
| `https://github.com/open-telemetry/semantic-conventions@v1.46.0[model]` | The archive of the GitHub repository at the tag, branch or commit after `@`. Without `@`, the default branch. |

```bash
otel-swissknife contract check -registry-download -contract semconv.yaml fixtures/*.json
```

```yaml
    registry:
      path: https://github.com/open-telemetry/semantic-conventions@v1.46.0[model]
```

The command keeps only the YAML files of a download, in a temporary directory, and removes them after the load. A download can have a maximum of 128 MiB, and its YAML files a maximum of 512 MiB. Other Git servers are not supported: clone the registry, and give its local directory. Without the flag, the command does not connect to a network, and a remote registry is an error. The proxy does not download registries.

CI checks the loader against the model of the latest semantic-conventions release (`make semconv-latest`).

### Registry of the proxy

The API, the UI and MCP do not read files on the proxy host from a contract. A registry rule for the proxy has no `path` or `paths`. It uses the registry of the proxy configuration:

```yaml
contracts:
  registries:
    - /etc/otel-swissknife/semconv/model
    - /etc/otel-swissknife/registry
```

The proxy loads the registry at start and at a config reload. If the registry cannot load at start, the proxy stops with an error. If it cannot load at a reload, the reload fails and the proxy keeps the old registry. In Kubernetes, mount the registry with `extraVolumes` and `extraVolumeMounts` of the Helm chart. `GET /api/v1/contracts/registry` and the MCP tool `get_contract_registry` show the paths and the number of attributes, metrics, events and spans.

## Check in CI

The `contract` command checks telemetry in CI. `contract run` runs your tests and checks the telemetry that they send. `contract check` checks files or a capture of a running proxy. The command writes text, JSON, JUnit XML, Markdown or SARIF. A baseline lets an old service fail only for new problems. A GitHub Action is in the repository. See [Contracts in CI](contracts-ci.md).

## Check in the UI

1. Open a signal page and click **Insights**, then **Contracts**.
2. Select the capture and, if necessary, a time range.
3. Type or paste the contract, or click **Open file**. **Example** puts an example contract for the signal in the editor. **Registry rule** adds a rule that checks the signal against the [registry of the proxy](#registry-of-the-proxy).
4. Click **Check contract**.

The text next to **Check contract** shows the registry of the proxy: the number of attributes, metrics and events. If the proxy has no registry, it tells you to set `contracts.registries`.

The result shows each rule with its status, the counts and the problems. Click an item name to open the item. The browser keeps the text of the contract for each signal.

## API and MCP

`POST /api/v1/contracts/check` checks a capture of the proxy. The body has:

- `contract`: the contract file as text (YAML or JSON).
- `capture`: the capture ID, or a live tail such as `tail-traces`.
- `source`: `memory` (the default) or `store`.
- `from`, `to`: optional RFC 3339 times that limit the items by capture time.

The answer is the result of the contract. The MCP tool `check_contract` does the same.

## Limits

- A cardinality limit counts a maximum of 100,000 values. A larger count shows as "100000 or more".
- An input file can have a maximum of 256 MiB.
- Only a contract file can use `include`.
- A registry can have a maximum of 5,000 files. Only the CLI downloads remote registries, with `-registry-download`.
- A span definition applies only to the spans that a rule selects. The rule does not find the definition from the span name.
- The rule does not check span links, entity associations, or the refinements of metrics and events.
