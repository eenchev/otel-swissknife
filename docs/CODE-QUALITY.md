# Code quality rules

Lint, complexity and format rules apply from the first line of code. CI fails when it finds a problem. The `ci-passed` check includes all jobs.

## Go

The configuration is [`.golangci.yml`](../.golangci.yml). golangci-lint runs it, at the `GOLANGCI_LINT_VERSION` that the `Makefile` sets.

| Rule | Limit |
|---|---|
| Cyclomatic complexity (`gocyclo`, `cyclop`) | 15 for each function, average 8 for each package |
| Cognitive complexity (`gocognit`) | 30 |
| Function length (`funlen`) | 80 lines, 50 statements |
| Nested `if` complexity (`nestif`) | 5 |
| Maintainability index (`maintidx`) | minimum 30 |
| Duplicated blocks (`dupl`) | 120 tokens |
| Line length (`lll`) | 120 (not in tests) |
| Formatting | `gofumpt` (more rules) and `goimports`, with the module as the local prefix |

The configuration also enables correctness checks (`errorlint`, `exhaustive`, `forcetypeassert`, `contextcheck`, `bodyclose`, `noctx`, `gosec` and others) and style checks (`revive`, `gocritic`, `errname`, `sloglint`, `perfsprint`, `intrange`, `nolintlint`). The size and complexity limits do not apply to tests. The correctness checks apply to tests.

A `//nolint` must name its linter and give a reason, for example:
`//nolint:gocognit // state machine, split would hide the transitions`.
Increase a limit in `.golangci.yml` only with a reason in the pull request.

```sh
make lint       # all checks, as CI runs them
make lint-fix   # apply the fixes that golangci-lint can make
make fmt        # gofumpt + goimports
```

## Front end (`web/`)

[`web/eslint.config.js`](../web/eslint.config.js) uses ESLint with the strict, type-checked rules of typescript-eslint and the React hooks rules (they also apply to Preact hooks). Prettier does the format ([`web/.prettierrc.json`](../web/.prettierrc.json)). The complexity limits are the same as for Go: cyclomatic 15, cognitive 30, 80 lines for each function, 4 levels of nesting, 4 parameters and 400 lines for each file. `web/.nvmrc` sets the Node version.

The CI job `web-lint` runs when `web/package.json` exists. This file must supply these scripts and devDependencies:

```json
{
  "scripts": {
    "lint": "eslint . --max-warnings=0",
    "format": "prettier --write .",
    "format:check": "prettier --check .",
    "typecheck": "tsc --noEmit"
  },
  "devDependencies": {
    "@eslint/js": "*",
    "eslint": "*",
    "eslint-config-prettier": "*",
    "eslint-plugin-react-hooks": "*",
    "eslint-plugin-sonarjs": "*",
    "globals": "*",
    "prettier": "*",
    "typescript": "*",
    "typescript-eslint": "*"
  }
}
```

To run these checks on your computer, run `make web-lint`.

## Test coverage

The `test` job measures the total statement coverage of all Go packages with `-coverpkg=./...`. Thus the end-to-end tests in `internal/e2e` count for each package that they run. The job fails when the total is less than `COVERAGE_MIN` in the `Makefile`.

| Item | Value |
|---|---|
| Minimum now (`COVERAGE_MIN`) | 65% |
| Target | 80% |

Each new feature must come with tests that keep the total at or above the minimum. Increase `COVERAGE_MIN` in steps to the target when the total increases. Do not decrease it.

## Tests that always give the same result

A test must pass on a busy computer, at each time and date, and in each order:

- Do not use a short sleep to wait for a result. Wait for the condition, with a limit of 30 seconds or more. A long limit costs time only when the test fails.
- Do not set a small maximum time for an operation. If the time is important, use a fake clock (`testing/synctest`).
- Stop the background work before the test ends. `testutil.Background` runs a function and waits for its end. Without the wait, the function can write to a folder that the test removes.
- Do not let the result depend on the current hour or date. Use a fake clock, or calculate the time from the start of a segment.
- Reset the counters of the process, or use new names. Another test, or the same test with `-count=2`, can change them.
- Make the queues of a destination larger than the traffic of the test. A full queue drops requests.

The `race` job and the UI tests run in a random order. The log shows the seed. To get the same order again, use `go test -shuffle=<seed>` or `npx vitest run --sequence.seed=<seed>`.

To find a test that is not stable, run it many times on a busy computer: `go test -race -count=20 -cpu=1,4 ./internal/cluster`.

To measure the coverage on your computer, run `make cover`. To see each function, run `go tool cover -func=coverage.out`.

## Standalone and distributed parity

A change must not remove a feature of the standalone role without a reason, and the distributed setup must give the same results. CI checks the two ([parity-tests.md](parity-tests.md)). After a change of the API, the MCP tools, the configuration keys, the flags, the pages or the metrics, run `make surface`.

## Documents

A Markdown document has a maximum of 800 lines (`DOC_MAX_LINES` in the `Makefile`). The CI job `docs` checks each `.md` file that git tracks, also `CHANGELOG.md`. When a document is longer, make it shorter or divide it into more documents. When `CHANGELOG.md` is too long, move the sections of its oldest minor version to `docs/changelog-X.Y.md` (for example [docs/changelog-0.0.md](changelog-0.0.md)). To run the check on your computer, run `make doc-length`.

## Changelog

Each pull request that a user can notice adds one file to [`changes/`](../changes/README.md). Do not change `CHANGELOG.md` in the pull request. Thus two pull requests never change the same lines. The release combines the files ([RELEASING.md](RELEASING.md#release-notes)). The CI job `release-tooling` checks the format of the files, and refuses an `## Unreleased` section in `CHANGELOG.md`. To run the check on your computer, run `make changelog-check`.

## Pre-commit hook

Run `make hooks` one time for each clone. This sets git to use [`.githooks/pre-commit`](../.githooks/pre-commit). When Go files are staged, the hook runs `make lint`. When files in `web/` are staged, the hook runs the web checks.

## Editors

[`.editorconfig`](../.editorconfig) sets the line endings and the final newline. It sets tabs for Go and Makefiles, and two spaces for all other files.
