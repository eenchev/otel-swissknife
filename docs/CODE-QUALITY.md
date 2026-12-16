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

## Pre-commit hook

Run `make hooks` one time for each clone. This sets git to use [`.githooks/pre-commit`](../.githooks/pre-commit). When Go files are staged, the hook runs `make lint`. When files in `web/` are staged, the hook runs the web checks.

## Editors

[`.editorconfig`](../.editorconfig) sets the line endings and the final newline. It sets tabs for Go and Makefiles, and two spaces for all other files.
