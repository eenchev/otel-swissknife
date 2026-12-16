# Code quality rules

Lint, complexity and formatting rules are enforced from the first line of
code. CI fails on any finding, and the `ci-passed` check covers every job.

## Go

The config is [`.golangci.yml`](../.golangci.yml), run by golangci-lint at the
`GOLANGCI_LINT_VERSION` pinned in the `Makefile`.

| Rule | Limit |
|---|---|
| Cyclomatic complexity (`gocyclo`, `cyclop`) | 15 per function, average 8 per package |
| Cognitive complexity (`gocognit`) | 30 |
| Function length (`funlen`) | 80 lines, 50 statements |
| Nested `if` complexity (`nestif`) | 5 |
| Maintainability index (`maintidx`) | at least 30 |
| Duplicated blocks (`dupl`) | 120 tokens |
| Line length (`lll`) | 120 (not in tests) |
| Formatting | `gofumpt` (extra rules) and `goimports` with the module as local prefix |

It also enables a set of correctness checks (`errorlint`, `exhaustive`,
`forcetypeassert`, `contextcheck`, `bodyclose`, `noctx`, `gosec` and others)
and style checks (`revive`, `gocritic`, `errname`, `sloglint`, `perfsprint`,
`intrange`, `nolintlint`). Tests are exempt from the size and complexity
limits, but not from the correctness checks.

A `//nolint` has to name its linter and give a reason:
`//nolint:gocognit // state machine, split would hide the transitions`.
Raise a limit in `.golangci.yml` only with a reason in the pull request.

```sh
make lint       # every check, as CI runs it
make lint-fix   # apply the fixes golangci-lint can make itself
make fmt        # gofumpt + goimports
```

## Front end (`web/`)

[`web/eslint.config.js`](../web/eslint.config.js) uses ESLint with
typescript-eslint's strict, type-checked rules, the React hooks rules (which
also hold for Preact hooks) and Prettier for formatting
([`web/.prettierrc.json`](../web/.prettierrc.json)). The complexity limits
match the Go side: cyclomatic 15, cognitive 30, 80 lines per function,
4 levels of nesting, 4 parameters and 400 lines per file. The Node version is
in `web/.nvmrc`.

CI's `web-lint` job runs once `web/package.json` exists, which must provide
these scripts and devDependencies:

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

Run `make web-lint` to run them locally.

## Pre-commit hook

`make hooks` once per clone points git at [`.githooks/pre-commit`](../.githooks/pre-commit).
The hook runs `make lint` when Go files are staged, and the web checks when
files under `web/` are staged.

## Editors

[`.editorconfig`](../.editorconfig) sets line endings, the final newline,
tabs for Go and Makefiles, and two spaces for everything else.
