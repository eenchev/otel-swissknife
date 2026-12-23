# Parity tests

The standalone role is a complete product. The distributed setup (Main, ingestors and analyzers, [cluster.md](cluster.md)) must look the same to a user. The tests in [`internal/parity`](../internal/parity) check two things:

- The distributed setup gives the same results as the standalone role.
- No feature of the standalone role goes away without a reason.

The tests build the program and start it as real processes. They need no network and no other tool.

## Compare the two deployments

`make parity` starts each scenario two times: on one standalone process, and on a cluster with Main, two ingestors and one analyzer. The roles use a file store, as all roles speak only through the shared storage. A fake backend keeps the data that it gets.

A scenario does what a user does, for example: export a span, select **Redact**, export again. It returns what the user sees. The test compares the two results, field by field.

The file `internal/parity/testdata/parity-allowed.yaml` has the known differences:

```yaml
- {scenario: pages, field: stats/traces/history/fields, gap: by-design, reason: Main tells which ingestors are in the sums}
```

`field` is the path of the value. `*` agrees with one part of the path. `gap` is the number of the gap in the parity plan, or `by-design`.

The test fails in these two conditions:

- There is a difference that is not in the file. Correct the code. Add an entry only for a gap that has a plan.
- An entry has no difference left. Remove the entry.

`go test -short` and the race detector do not run the scenarios.

### Accepted differences

These differences are necessary. They add information. They do not remove a function.

| Difference | Reason |
|---|---|
| The items of a capture in a cluster have `event_id` | The ingestor gives each request a unique id in the archive. The analyzer uses it to keep each item one time. In the standalone role there is no archive and no second reader. |
| `GET /api/v1/stats/{signal}/history` on Main has `instances` | Main adds the histories of the ingestors. The list tells which ingestors are in the sums. |

### Add a scenario

1. Write a function that uses the deployment and returns the result. Do not return times, ports or ids that change.
2. Add it to `scenarios` in `scenarios_test.go`. Set `analyzers: 2` when the result must be correct over more than one analyzer.
3. Wait for a condition with `wait`. Use `poll` for an effect that a deployment possibly does not have. Do not use a fixed delay as the only wait.
4. Return full answers with `value`, not only status codes. `value` removes the fields that change (times, durations, ids) and the fields that name a process. If the order of items of different requests is in the answer, use `inOrder`: a cluster puts the requests in different partitions.
5. Include wrong input (an unknown id, a bad body). The error text must be the same.

Each new feature that a user sees in the two deployments needs a scenario, or a step in one.

## Protect the standalone role

The file `internal/parity/testdata/standalone-surface.txt` has one line for each thing that a user can use in the standalone role:

| First word | Content |
|---|---|
| `api`, `param`, `request`, `response` | The API operations, their parameters and their fields (three levels) |
| `mcp` | The MCP tools, the answer of each tool, and the instructions |
| `config`, `flag` | The keys of the configuration file and the command-line flags |
| `ui` | The pages, the sidebar views, the insights and the pipeline steps |
| `metric`, `metric-group` | The own metrics of a new process and the metric groups |

`TestStandaloneSurface` fails when the file is out of date. After a change, run `make surface` and commit the file. For a change of the API, run `make openapi` first.

CI compares the file with the main branch (`tools/check-surface.sh`). A new line is always correct. A removed line makes CI fail, unless `standalone-removed.txt` in the same folder gives the reason:

```text
api GET /api/v1/old # replaced by GET /api/v1/new
response GET /api/v1/old * # replaced by GET /api/v1/new
```

A `*` at the end is for all lines that start with this text. Do not remove a standalone feature to make the two deployments equal.
