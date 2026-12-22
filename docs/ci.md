# CI

CI (`.github/workflows/ci.yml`) runs for each push to `main` and for each pull request. All jobs run at the same time. The `ci-passed` job passes only when all other jobs passed. [Releasing](RELEASING.md) tells how a release uses CI.

## Jobs

| Job | What it checks |
| --- | --- |
| `test` | The check of the standalone surface ([parity-tests.md](parity-tests.md)), format, `go mod tidy`, `go vet`, the tests (step *Run the tests*) and the total coverage |
| `race` | The tests with the race detector |
| `lint` | golangci-lint with `.golangci.yml` |
| `web-lint` | Lint, format, type check, tests and build of the front end |
| `build` | A build of the proxy and the MCP server for each release platform |
| `conformance` | The OTLP conformance suite against each Collector version in `tools/otelcol-versions.txt` |
| `spanmetrics-parity`, `semconv-latest` | The span-metrics preview and the Weaver loader against the real projects |
| `bench` | One short run of each benchmark |
| `image` | The two images for `linux/amd64` and `linux/arm64`, without a push |
| `chart`, `docs`, `release-tooling`, `demo` | The chart, the document length and OpenAPI lint, the release scripts, the demo Worker |

A newer push to a pull request stops the CI run of the push before it. Runs on `main` do not stop.

Other scheduled workflows:

| Workflow | What it does |
|---|---|
| `update-pins.yml` | Each week: updates the Go, tool and Node pins ([Dependency updates](DEPENDENCIES.md)) |
| `otelcol-update.yml` | Each Tuesday: adds a new Collector release and merges its pull request when CI passes ([Collector compatibility](collector-compatibility.md#update-policy)) |
| `govulncheck.yml` | Looks for known vulnerabilities in the Go code |

## Caches

Each Go job has its own Go build and module cache. The `cache` input of [`.github/actions/setup-go`](../.github/actions/setup-go/action.yml) gives its name. The key contains the name, the Go version, the hash of all `go.sum` files and the commit:

- A push to `main` restores the newest cache of the job and saves a new one at the end.
- A pull request, a tag and a manual run only restore the cache of `main`. They do not save a cache.
- A job that uses the cache of another job sets `save: 'false'`. For example, the release `archives` jobs use the cache of the CI `build` job.

The `Dockerfile` builds Go with `RUN --mount=type=cache`. The BuildKit layer cache (`type=gha`) does not keep this mount. Thus [`.github/actions/image-go-cache`](../.github/actions/image-go-cache/action.yml) puts the Go build cache into the mount before the build, with [buildkit-cache-dance](https://github.com/reproducible-containers/buildkit-cache-dance). On a push to `main`, it copies the mount out again and saves it. The release `images` job restores this cache.

The front-end jobs use the npm cache of `actions/setup-node`.

When a cache is not found, a job does a full build. The result is the same, only slower.
