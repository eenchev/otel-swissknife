# Dependency updates

Dependency updates come as pull requests each Tuesday morning (Sofia time).

| Item | Updated by | Branch or pull request |
|---|---|---|
| Go modules (`go.mod`) | Dependabot. Minor and patch updates are grouped. A person does major updates. | `dependabot/go_modules/...` |
| GitHub Actions in workflows and `.github/actions` | Dependabot, grouped | `dependabot/github_actions/...` |
| npm packages in `web/` and `demo/` | Dependabot. Minor and patch updates are grouped. | `dependabot/npm_and_yarn/...` |
| Docker base images | Dependabot | `dependabot/docker/...` |
| The Go version for the image and CI builds (`Dockerfile` `GO_VERSION`) | `update-pins.yml` | `deps/pins` |
| golangci-lint, Helm and govulncheck (`Makefile`) | `update-pins.yml` | `deps/pins` |
| Node LTS (`web/.nvmrc`) | `update-pins.yml` | `deps/pins` |
| Collector releases (conformance versions, catalog, field schema) | `otelcol-update.yml`, each Tuesday. It merges the pull request when CI passes. See [Collector compatibility](collector-compatibility.md#update-policy). | `deps/otelcol` |

The Dependabot configuration is in [`.github/dependabot.yml`](../.github/dependabot.yml).
Dependabot cannot read the pins of the three `update-pins.yml` rows of the table. Thus [`.github/workflows/update-pins.yml`](../.github/workflows/update-pins.yml) runs [`tools/update-pins.sh`](../tools/update-pins.sh) to update them. Before it opens or updates the `deps/pins` pull request, the workflow runs the lint, the tests, the chart checks and the image build with the new versions. Then it starts CI on the branch, thus the pull request shows the usual checks. You can also start the workflow at any time from the Actions tab (*Run workflow*).

The workflow does not change the `go` line of `go.mod`. This line is the oldest Go version that the module supports, not the version for the build. Change it manually when the code needs a newer language feature.

`web/package.json` holds TypeScript at `~6.0.3`. Do not update TypeScript to 7 until `typescript-eslint` supports it. `.github/dependabot.yml` ignores TypeScript 7 and later; remove that entry then. The peer range of `typescript-eslint` 8.76 is `<6.1.0`, and with TypeScript 7 the lint stops with an error.

`web/package.json` has an `overrides` entry for `css-select` at `^7.0.0`. The build plugin `@preact/preset-vite` 2.10 gets `css-select` 5 through `vite-prerender-plugin` and `node-html-parser` 6. `css-select` 5 uses `css-what` 6, which has moderate advisories (GHSA-4x64-245j-54h4, GHSA-2xp8-p559-r942, GHSA-9j36-46c5-8qff). Version 7 uses the fixed `css-what` 8. The build output does not change. Remove the entry when `@preact/preset-vite` gets a fixed `node-html-parser`. `npm audit` must show 0 vulnerabilities in `web/` and `demo/`.

To run the update on your computer, use:

```sh
sh tools/update-pins.sh
```
