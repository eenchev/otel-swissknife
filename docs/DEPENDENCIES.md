# Dependency updates

Dependency updates arrive as pull requests every Tuesday morning (Sofia time).

| What | Updated by | Branch / PR |
|---|---|---|
| Go modules (`go.mod`) | Dependabot, minor and patch grouped; majors are left to a person | `dependabot/go_modules/...` |
| GitHub Actions in workflows and `.github/actions` | Dependabot, grouped | `dependabot/github_actions/...` |
| npm packages in `web/` | Dependabot, minor and patch grouped | `dependabot/npm_and_yarn/...` |
| Docker base images | Dependabot | `dependabot/docker/...` |
| The Go the image and CI build with (`Dockerfile` `GO_VERSION`) | `update-pins.yml` | `deps/pins` |
| golangci-lint, Helm and govulncheck (`Makefile`) | `update-pins.yml` | `deps/pins` |
| Node LTS (`web/.nvmrc`) | `update-pins.yml` | `deps/pins` |

Dependabot is configured in [`.github/dependabot.yml`](../.github/dependabot.yml).
Dependabot cannot read the pins in the second half of the table, so
[`.github/workflows/update-pins.yml`](../.github/workflows/update-pins.yml)
runs [`tools/update-pins.sh`](../tools/update-pins.sh) and handles them.
That workflow runs the lint, the tests, the chart checks and the image build
against the new versions before it opens or updates the `deps/pins` pull
request. It then dispatches CI on the branch, so the pull request shows the
usual checks. You can also run it at any time from the Actions tab (*Run
workflow*).

`go.mod`'s `go` line is not moved: it is the oldest Go the module supports,
not the one it is built with. Raise it by hand when the code needs a newer
language feature.

Run the update locally with:

```sh
sh tools/update-pins.sh
```
