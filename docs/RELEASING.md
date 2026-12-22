# Releasing

The application and the Helm chart have separate releases. Each has its own tag and workflow. A chart fix does not need an application release. An application release does not publish the chart again.

| Item | Tag | Workflow | Publishes |
|---|---|---|---|
| Application | `vMAJOR.MINOR.PATCH` | `.github/workflows/release.yml` | Image `ghcr.io/eenchev/otel-swissknife`, binaries in a GitHub Release |
| Helm chart | `chart/otel-swissknife-MAJOR.MINOR.PATCH` | `.github/workflows/release-chart.yml` | Chart `oci://ghcr.io/eenchev/charts/otel-swissknife`, the `.tgz` in a GitHub Release |

Both workflows publish with their own `GITHUB_TOKEN`. You do not have to set a secret.

## CI must pass first

CI (`.github/workflows/ci.yml`) runs for each push to `main` and for each pull request. Its `ci-passed` job is the only check to require in branch protection. [CI](ci.md) tells which jobs it runs and how it caches builds.

A release publishes nothing if CI did not pass on the commit of the tag. Each release workflow starts with a `preflight` job. This job examines the format of the tag and runs `tools/ci-passed.py`. The script reads the `ci.yml` runs of that commit through the GitHub API. CI passed when these two conditions are true:

- The newest completed run on `main` for the commit has the result `success`. A push of the commit or a manual run (`workflow_dispatch`) on `main` starts such a run. A merge by a workflow, such as [`otelcol-update`](collector-compatibility.md#update-policy), starts no push run, thus that workflow starts CI on `main` after the merge.
- Its step *Run the tests* ran.

Pull request runs are not included, because they tested a merge, not the commit. Thus a tag must refer to a commit on `main`.

When you push a tag immediately after the merge of its commit, the workflow waits for the CI run of that commit, for a maximum of one hour. If CI failed, the release stops before it builds anything. If a run failed for a random reason, run it again. Then run the release again from its page in Actions, or delete the tag and push it again:

```sh
git push --delete origin v0.1.0
git push origin v0.1.0
```

## Release notes

The description of a Release is its section of [`CHANGELOG.md`](../CHANGELOG.md): `## app X.Y.Z` for the application, `## chart X.Y.Z` for the chart. Each pull request adds its user-facing lines as one file in [`changes/`](../changes/README.md).

In the release pull request, `tools/changelog.py release` combines these files into the new sections of `CHANGELOG.md`, and removes the files. Then read the new sections and make them shorter where necessary: the script only puts the lines together. Each section starts with `### What changed for you`. This part tells what a person who upgrades must do or will see. If there is nothing, it says "Nothing; you can upgrade without changes.". `### New` and `### Fixed` follow when they have lines.

`tools/release-notes.sh app|chart VERSION` shows a section without its heading. Both workflows run it before they build anything. They fail when the section is missing, or when it does not start with `### What changed for you` and a line below it.

## Release the application

1. Make the `## app 0.1.0` section in `CHANGELOG.md`:

   ```sh
   python3 tools/changelog.py release --app 0.1.0
   ```

   To release the chart at the same time, add `--chart 0.1.0`. Without it, the chart lines stay in `changes/` for the next chart release. Edit the section. Immediately before you merge, make sure that `changes/` on `main` has no new file. If it has one, move its lines into the section and remove the file. Commit, push to `main` (or merge the pull request) and wait until CI passes.
2. Tag that commit and push the tag:

   ```sh
      git tag -a v0.1.0 -m "otel-swissknife v0.1.0"
      git push origin v0.1.0
      
   ```

Then `release.yml` does these steps. The sequence makes sure that a failure leaves nothing partly published.

1. These jobs run in parallel:
   - `preflight` waits until CI passed on the commit. The release does not run the tests again, because CI ran them on this commit.
   - `version` examines the tag and reads the release notes.
   - `archives` builds the archives of the proxy (`otel-swissknife`) and of the MCP server (`otel-swissknife-mcp`) for linux, darwin (amd64, arm64) and windows (amd64). Each platform is one job. They start from the Go build cache of the CI `build` job on `main`.
   - `images` builds the two images for `linux/amd64` and `linux/arm64`, but does not push them. It starts from the BuildKit cache and the Go build cache of the CI image job on `main`, and writes its own BuildKit cache. The MCP server image is the target `mcp` of the `Dockerfile`.
2. When all jobs passed, `publish` writes one `otel-swissknife-<version>-sha256sums.txt` for all archives. It pushes the images as `ghcr.io/eenchev/otel-swissknife:<version>` and `ghcr.io/eenchev/otel-swissknife-mcp:<version>`, with an SBOM and build provenance. The push uses the cache of the `images` job, thus it builds nothing again.
3. It signs the images (by digest) and the checksums file with keyless cosign, and verifies them.
4. It makes the GitHub Release "otel-swissknife v<version>" as a draft with all assets. Then it publishes the Release.
5. For each image, it moves `MAJOR.MINOR` to the new image when the image is the newest of its line. It moves `latest` when the image is the newest of all. A patch to an older line does not change `latest`.

A pull request that changes `release.yml` runs the `version`, `archives` and `images` jobs as a dry run, with the version 0.0.0. A dry run publishes nothing.

The build writes the version into the binary with `-ldflags "-X main.version=<version> -X main.revision=<commit>"`.

When you run a release again, it does all steps again and replaces the assets of the Release.

### Verify a release

```sh
cosign verify ghcr.io/eenchev/otel-swissknife:0.1.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity https://github.com/eenchev/otel-swissknife/.github/workflows/release.yml@refs/tags/v0.1.0

cosign verify-blob --bundle otel-swissknife-0.1.0-sha256sums.txt.sigstore.json \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity https://github.com/eenchev/otel-swissknife/.github/workflows/release.yml@refs/tags/v0.1.0 \
  otel-swissknife-0.1.0-sha256sums.txt
sha256sum -c otel-swissknife-0.1.0-sha256sums.txt
```

## Release the chart

`charts/otel-swissknife/Chart.yaml` contains the `version` of the chart and the default `appVersion` that it deploys. The workflow refuses a tag that is different from `version`. It also refuses a chart when the `appVersion` image is not on GHCR. Thus, release the application first.

1. Increase `version` in `Chart.yaml`. Set `appVersion` to the application release that the chart deploys, and the tags in `artifacthub.io/images` to the same value. When the application and the chart are released together, `appVersion` is the same as `version`. The chart deploys the proxy and MCP server images with the `appVersion` tag, never `latest`. CI checks this (`tools/check-chart-images.sh`). If the application release did not make the `## chart 0.1.0` section in `CHANGELOG.md`, run `python3 tools/changelog.py release --chart 0.1.0` and edit the section. Commit, push to `main` and wait until CI passes.
2. Tag and push:

   ```sh
      git tag -a chart/otel-swissknife-0.1.0 -m "otel-swissknife chart 0.1.0"
      git push origin chart/otel-swissknife-0.1.0
      
   ```

`release-chart.yml` lints and renders the chart, packages it and pushes it to `oci://ghcr.io/eenchev/charts`. It signs the chart with cosign by digest. Before it packages the chart, it adds the annotation `artifacthub.io/changes` to `Chart.yaml` with [`tools/chart-changes.py`](../tools/chart-changes.py). Artifact Hub shows this annotation as the changelog of the version. The lines come from the `## chart X.Y.Z` section of `CHANGELOG.md`: `### What changed for you` gives `changed`, `### New` gives `added` and `### Fixed` gives `fixed`. Thus, write each change as one list item. It pushes [`artifacthub-repo.yml`](../artifacthub-repo.yml) to the tag `artifacthub.io` of the chart repository. Artifact Hub reads this file and shows the repository as "Verified publisher". Do not change the `repositoryID` in this file. To push the file without a chart release, run the `artifacthub-metadata` workflow (Actions, Run workflow). It also runs when the file changes on `main`. `make helm-test` checks the file, and checks that `values.schema.json` refuses unknown values. It makes a GitHub Release "otel-swissknife chart <version>" with the `.tgz`. This Release is not marked as latest, thus the Release of the application stays the latest Release of the repository.

To install the chart, use:

```sh
helm install otel-swissknife oci://ghcr.io/eenchev/charts/otel-swissknife --version 0.1.0
```

## First release on a new repository

On the first push, GHCR makes the `otel-swissknife` and `charts/otel-swissknife` packages as private. Make them public one time in the *Packages* of the repository (Package settings, Change visibility). Then you can pull them without a login. In *Settings, Actions, General*, the workflow permissions can stay read-only. Each job asks for the permissions that it needs.
