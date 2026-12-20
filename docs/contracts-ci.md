# Contracts in CI

This document tells how to check [telemetry contracts](contracts.md) in CI. The `contract` command is in the `otel-swissknife` binary and in the Docker image. It has two subcommands:

- `contract run` runs a command, for example your tests, and checks the telemetry that the command sends.
- `contract check` checks OTLP/JSON or protobuf files, capture bundles or a capture of a running proxy.
- `contract fixture` writes inputs or a capture as an OTLP/JSON fixture.

The command runs standalone. It does not start the proxy and it needs no config file. It connects to a proxy only when you set `-proxy`.

The exit code is 0 when all contracts pass, 1 when a contract fails, and 2 for an error, for example a bad contract or an input that the command cannot read. For `contract run`, the exit code is also 1 when the command fails.

## Run the tests and check their telemetry

`contract run` starts an OTLP receiver on a free port of `127.0.0.1`. Then it runs the command after `--` with these variables:

- `OTEL_EXPORTER_OTLP_ENDPOINT`: the address of the receiver.
- `OTEL_EXPORTER_OTLP_PROTOCOL`: the value of `-protocol`.
- `OTEL_EXPORTER_OTLP_INSECURE`: `true`.

The command removes the signal-specific variables, such as `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, because they have priority over `OTEL_EXPORTER_OTLP_ENDPOINT`. Other variables, such as `OTEL_EXPORTER_OTLP_HEADERS`, do not change.

```bash
otel-swissknife contract run -contract telemetry/contract.yaml -- make test
```

When the command stops, `contract run` waits for late exports (`-drain`), and then checks all items. The output of the command goes to stderr. The result goes to stdout.

| Flag | Function |
|---|---|
| `-protocol` | `http/protobuf` (the default), `http/json` or `grpc`. Use the protocol that the exporter of the service uses. |
| `-drain` | The time to wait for late exports after the command stops. The default is 1 s. |
| `-duration` | Stop the command after this time, for example `2m`. Use it for a command that does not stop by itself, such as a server. A stop by `-duration` is not a failure. The default is 0: wait until the command stops. |

Most SDKs export at the end of the process. Make sure that the tests shut down the SDK, or the last spans can be lost.

## Check files or a capture

```bash
otel-swissknife contract check -contract checkout.yaml fixtures/*.json
```

```bash
docker run --rm -v "$PWD:/work" -w /work ghcr.io/eenchev/otel-swissknife:latest \
  contract check -contract checkout.yaml fixtures/traces.json
```

An input is one of these:

- A [capture bundle](bundles.md).
- An OTLP/JSON file: one export request, or one request on each line. The Collector `file` exporter writes this format.
- An OTLP protobuf file: one export request, or length-prefixed requests. The Collector `file` exporter writes length-prefixed requests with `format: proto`. The command also reads the two forms of `compression: zstd`: one zstd stream, or zstd frames with a length prefix. The zstd forms can hold OTLP/JSON too. Protobuf does not tell its signal. Set `-signal`, or put `traces`, `metrics`, `logs` or `profiles` in the file name.
- `-` reads the input from stdin.

| Flag | Function |
|---|---|
| `-signal` | The signal of OTLP protobuf inputs: `traces`, `metrics`, `logs` or `profiles`. |
| `-proxy URL`, `-capture ID` | Also check a capture of a running proxy, for example `-proxy http://localhost:8080 -capture tail-traces`. |
| `-timeout` | The time limit of the download from the proxy. The default is 30 s. |

To check the telemetry of the tests with a running proxy:

1. Start OTEL SwissKnife with the `blackhole` destination.
2. Point the exporter of the service to the proxy.
3. Run the tests.
4. Run `contract check` with `-proxy` and `-capture tail-traces`.

[examples/contracts/ci.sh](../examples/contracts/ci.sh) does these steps. `contract run` is simpler when the tests run on the same computer.

## Make fixtures

A fixture is a file of telemetry for `contract check`. `contract fixture` reads the same inputs as `contract check`, also a capture with `-proxy` and `-capture`. It writes OTLP/JSON to stdout, one export request on each line.

```bash
otel-swissknife contract fixture -redact -proxy http://localhost:8080 -capture tail-traces > fixtures/traces.json
otel-swissknife contract fixture -signal traces collector-output.pb > fixtures/traces.json
```

`-redact` masks secrets and personal data, as a redacted [capture bundle](bundles.md) does. Use it before you commit a fixture. The other flags are `-signal` and the flags of the proxy connection.

### Connect to a protected proxy

The flags in this section apply only with `-proxy`, for `contract check` and `contract fixture`. Without `-proxy`, the command does not connect to a network and refuses these flags.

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

## Flags of run and check

| Flag | Function |
|---|---|
| `-contract FILE` | The contract file. Use the flag again for more contracts. |
| `-format` | The format of stdout: `text` (the default), `json`, `junit`, `markdown` or `sarif`. |
| `-report FORMAT:FILE` | Also write the result in this format to a file, for example `-report sarif:contract.sarif`. Use the flag again for more files. |
| `-strict` | Fail also when a `warning` rule fails. |
| `-baseline FILE` | Fail only for problems that are not in this file. See [Baseline](#baseline). |
| `-registry-download` | Let registry rules download remote Weaver registries. See [Remote registries](contracts.md#remote-registries). |

### Output formats

- `text` is for the log.
- `json` is the full result. It is also the format of a baseline.
- `junit` is JUnit XML. CI systems show it as test results: a test suite for each contract and a test case for each rule. A failed `warning` rule passes, with its problems as output.
- `markdown` is a table for each contract and the problems of each failed rule. Use it for a comment on a pull request, or append it to `$GITHUB_STEP_SUMMARY`.
- `sarif` is SARIF 2.1.0 for GitHub code scanning. Each problem is a result. Telemetry has no source line, so the location is the line of the rule in the contract file.

### Baseline

A baseline lets you add a contract to an old service, and fail only for new problems:

1. Write the baseline: `contract check -contract c.yaml -format json fixtures/*.json > baseline.json`.
2. Commit `baseline.json`.
3. In CI, add `-baseline baseline.json`.

A problem is a check and a field of a rule, for example `require attributes.http.route` of the rule "HTTP server spans". A problem of the baseline does not fail the rule, also when its count changes. The result counts these violations as `known`. When you correct a problem, write the baseline again.

The baseline has a maximum of 20 problems for each rule, the same as the result.

## GitHub Action

The repository is also a GitHub Action. It installs the release binary, runs the check, and writes the Markdown result to the job summary. It runs on Linux and macOS runners. Pin the action to a release tag, such as `@v0.2.0`, to get the same version each time. `contract run`, `-report`, `-baseline`, Markdown and SARIF need a release after 0.1.4.

```yaml
- uses: eenchev/otel-swissknife@main
  with:
    contract: telemetry/contract.yaml
    run: make test
    sarif: contract.sarif
- uses: github/codeql-action/upload-sarif@v3
  if: always()
  with:
    sarif_file: contract.sarif
```

| Input | Function |
|---|---|
| `contract` | The contract files, one on each line. Required. |
| `run` | A command to run with `contract run`. Give `run` or `inputs`. |
| `inputs` | Files for `contract check`, one on each line. Shell globs are expanded. |
| `protocol`, `duration` | The `-protocol` and `-duration` flags of `contract run`. |
| `baseline`, `strict` | The `-baseline` and `-strict` flags. |
| `sarif`, `junit`, `json` | Also write the result in this format to this file. |
| `version` | The release to install, for example `0.2.0`. The default is `latest`. Use the release of the action tag. |

The output `exit-code` is the exit code of the command. The step fails when the exit code is not 0. To continue, set `continue-on-error: true` on the step.

[examples/contracts/github-actions.yml](../examples/contracts/github-actions.yml) is a full job.

## Related

- [Telemetry contracts](contracts.md): the contract file and the rules.
- [Capture bundles](bundles.md): an input of `contract check`.
