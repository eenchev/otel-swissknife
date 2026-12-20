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
| `rules` | The rules. Each rule checks the items of one signal. |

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

### Results

Each rule gets a status:

- **pass**: The rule found no violation.
- **fail**: The rule found one or more violations.
- **skip**: The input has no items of the signal of the rule, and `min_items` is 0.

A result shows the number of items that the rule checked, the number of items that failed and the number of violations. It also shows the problems of the rule: one row for each check and field, with the count and the first violation as an example. A rule shows a maximum of 20 problems. The example has the problem, the item name, the service, the trace ID and the file or capture. An item from a capture also has its sequence number.

The contract fails when an `error` rule fails.

## Semantic convention registry

A rule with `registry` checks the items against a [Weaver](https://github.com/open-telemetry/weaver) registry. A registry is a directory of YAML files that define attributes, metrics and events. The OpenTelemetry semantic conventions are such a registry. Your team can also write its own registry.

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
| `require` | The item does not have an attribute that the registry metric or event requires. |

The rule checks the resource, scope and item attributes. It checks metrics by name, log records by `event_name` and span events by name. Use `when` to check only some items. Use `severity: warning` for `strict` while you add the missing definitions.

To use the OpenTelemetry semantic conventions, get the model:

```sh
git clone --depth 1 https://github.com/open-telemetry/semantic-conventions
```

Then add `semantic-conventions/model` to `paths`.

### Registry of the proxy

The API, the UI and MCP do not read files on the proxy host from a contract. A registry rule for the proxy has no `path` or `paths`. It uses the registry of the proxy configuration:

```yaml
contracts:
  registry:
    - /etc/otel-swissknife/semconv/model
    - /etc/otel-swissknife/registry
```

The proxy loads the registry at start and at a config reload. If the registry cannot load at start, the proxy stops with an error. If it cannot load at a reload, the reload fails and the proxy keeps the old registry. In Kubernetes, mount the registry with `extraVolumes` and `extraVolumeMounts` of the Helm chart. `GET /api/v1/contracts/registry` and the MCP tool `get_contract_registry` show the paths and the number of attributes, metrics and events.

## Check in CI

The `contract check` command is in the `otel-swissknife` binary and in the Docker image. The command runs standalone: it does not start the proxy, it needs no config file, and it needs no running proxy. It reads only the files that you give. It connects to a proxy only when you set `-proxy`.

```bash
docker run --rm -v "$PWD:/work" -w /work ghcr.io/eenchev/otel-swissknife:latest \
  contract check -contract checkout.yaml fixtures/traces.json
```

```bash
otel-swissknife contract check -contract checkout.yaml fixtures/*.json
```

An input is one of these:

- A [capture bundle](bundles.md).
- An OTLP/JSON file: one export request, or one request on each line. The Collector `file` exporter writes this format.
- `-` reads the input from stdin.

| Flag | Function |
|---|---|
| `-contract FILE` | The contract file. Use the flag again for more contracts. |
| `-format` | `text` (the default), `json` or `junit`. CI systems show JUnit XML as test results. |
| `-strict` | Fail also when a `warning` rule fails. |
| `-proxy URL`, `-capture ID` | Also check a capture of a running proxy, for example `-proxy http://localhost:8080 -capture tail-traces`. |
| `-timeout` | The time limit of the download from the proxy. The default is 30 s. |

### Connect to a protected proxy

The flags in this section apply only with `-proxy`. Without `-proxy`, the command does not connect to a network and refuses these flags.

| Flag | Function |
|---|---|
| `-username` | The user for [basic auth](ui-auth.md). Put the password in the `OTEL_SWISSKNIFE_PASSWORD` variable, or use `-password-file`. |
| `-password-file` | A file with the password. The command removes the line break at the end. |
| `-ca-file` | The CA bundle that signed the certificate of the proxy (`ui.tls`). |
| `-cert-file`, `-key-file` | A client certificate and its key, for mTLS. Use them when the proxy sets `ui.tls.client_ca_file`. mTLS is optional. |
| `-insecure-skip-verify` | Do not verify the certificate of the proxy. Use it only for tests. |

Do not put a password on the command line: other users of the computer can see it. A user name and password in the URL (`https://user:password@host:8080`) also work, but the variable or the file is safer.

```bash
export OTEL_SWISSKNIFE_PASSWORD="$CI_PROXY_PASSWORD"
otel-swissknife contract check -contract checkout.yaml \
  -proxy https://swissknife.example:8080 -capture tail-traces \
  -username ci -ca-file ca.crt -cert-file ci.crt -key-file ci.key
```

The exit code is 0 when all contracts pass, 1 when a contract fails, and 2 for an error, for example a bad contract or an input that the command cannot read.

To check the telemetry of the tests of a service:

1. Start OTEL SwissKnife with the `blackhole` destination.
2. Point the exporter of the service to the proxy.
3. Run the tests.
4. Run `contract check` with `-proxy` and `-capture tail-traces`.

[examples/contracts/ci.sh](../examples/contracts/ci.sh) does these steps. [examples/contracts/github-actions.yml](../examples/contracts/github-actions.yml) is a GitHub Actions job that shows the results.

## Check in the UI

1. Open a signal page and click **Insights**, then **Contracts**.
2. Select the capture and, if necessary, a time range.
3. Type or paste the contract, or click **Open file**. **Example** puts an example contract for the signal in the editor. **Registry rule** adds a rule that checks the signal against the [registry of the proxy](#registry-of-the-proxy).
4. Click **Check contract**.

The text next to **Check contract** shows the registry of the proxy: the number of attributes, metrics and events. If the proxy has no registry, it tells you to set `contracts.registry`.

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
- The command reads OTLP/JSON. It does not read OTLP protobuf files.
- A registry can have a maximum of 5,000 files. The rule does not read registry `imports` or remote registries. It does not match spans to span groups of the registry.
