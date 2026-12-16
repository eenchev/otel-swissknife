# Releasing

The application and the Helm chart are released independently, each from its
own tag and workflow. A chart fix needs no application release, and an
application release does not republish the chart.

| What | Tag | Workflow | Publishes |
|---|---|---|---|
| Application | `vMAJOR.MINOR.PATCH` | `.github/workflows/release.yml` | Image `ghcr.io/eenchev/otel-swissknife`, binaries on a GitHub Release |
| Helm chart | `chart/otel-swissknife-MAJOR.MINOR.PATCH` | `.github/workflows/release-chart.yml` | Chart `oci://ghcr.io/eenchev/charts/otel-swissknife`, the `.tgz` on a GitHub Release |

Both publish with the workflow's own `GITHUB_TOKEN`: no secret has to be set.

## CI has to pass first

CI (`.github/workflows/ci.yml`) runs on every push to `main` and on every pull
request. Its `ci-passed` job is the single check to require in branch
protection.

Neither release publishes anything unless CI has passed on the commit the tag
names. Each release workflow starts with a `preflight` job that checks the
tag's format and runs `tools/ci-passed.py`, which reads that commit's `ci.yml`
runs through the GitHub API. CI has passed when the newest finished run that a
push of that commit to `main` started concluded `success` and its step *Run
the tests* ran. Pull request runs do not count, since they tested a merge, not
the commit. A tag must therefore name a commit on `main`.

A tag pushed right after its commit is merged waits, for up to an hour, for
that commit's CI run. If CI failed, the release stops before anything is built.
After fixing a flaky run, re-run the release from its page under Actions, or
delete and push the tag again:

```sh
git push --delete origin v0.1.0
git push origin v0.1.0
```

## Release notes

A Release's description is its section of [`CHANGELOG.md`](../CHANGELOG.md):
`## app X.Y.Z` for the application, `## chart X.Y.Z` for the chart. Every pull
request adds its user-facing lines under `## Unreleased`. Every section begins
with `### What changed for you`: what someone upgrading must do or will notice,
or "Nothing; you can upgrade without changes.". `### New` and `### Fixed`
follow when they have lines.

`tools/release-notes.sh app|chart VERSION` prints a section without its
heading. Both workflows run it before building anything, and fail when the
section is missing or does not begin with `### What changed for you` and a
line under it.

## Releasing the application

1. Move the release's lines from `## Unreleased` into a new `## app 0.1.0`
   section in `CHANGELOG.md`, commit, push to `main` (or merge the pull
   request) and let CI pass.
2. Tag that commit and push the tag:

   ```sh
   git tag -a v0.1.0 -m "otel-swissknife v0.1.0"
   git push origin v0.1.0
   ```

`release.yml` then, in an order that leaves nothing half-published on a
failure:

1. runs the tests and builds the archives for linux, darwin (amd64, arm64) and
   windows (amd64), with `otel-swissknife-<version>-sha256sums.txt`, and builds
   the image for `linux/amd64` and `linux/arm64` without pushing;
2. pushes the image as `ghcr.io/eenchev/otel-swissknife:<version>`, with an
   SBOM and build provenance attached;
3. signs the image (by digest) and the checksums file with keyless cosign, and
   verifies both;
4. creates the GitHub Release "otel-swissknife v<version>" as a draft with every asset, then publishes it;
5. moves `MAJOR.MINOR` and `latest` to the new image when it is the newest of
   its line or of all. A patch to an older line leaves `latest` alone.

The version is stamped into the binary through
`-ldflags "-X main.version=<version> -X main.revision=<commit>"`.

Re-running a release repeats every step and replaces the Release's assets.

### Verifying a release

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

## Releasing the chart

`charts/otel-swissknife/Chart.yaml` holds the chart's `version` and the
`appVersion` it deploys by default. The workflow refuses a tag that disagrees
with `version`, and a chart whose `appVersion` image is not on GHCR, so
release the application first.

1. Bump `version` (and `appVersion`, to deploy a newer application) in
   `Chart.yaml`, add a `## chart 0.1.0` section to `CHANGELOG.md`, commit,
   push to `main` and let CI pass.
2. Tag and push:

   ```sh
   git tag -a chart/otel-swissknife-0.1.0 -m "otel-swissknife chart 0.1.0"
   git push origin chart/otel-swissknife-0.1.0
   ```

`release-chart.yml` lints and renders the chart, packages it, pushes it to
`oci://ghcr.io/eenchev/charts`, signs it with cosign by digest, and creates a
GitHub Release "otel-swissknife chart <version>" with the `.tgz` (not marked latest, so the application's
Release stays the repository's latest).

Install it with:

```sh
helm install otel-swissknife oci://ghcr.io/eenchev/charts/otel-swissknife --version 0.1.0
```

## First release on a new repository

GHCR creates the `otel-swissknife` and `charts/otel-swissknife` packages on the
first push, as private. Make them public once under the repository's
*Packages* (Package settings, Change visibility) so they can be pulled without
a login. In *Settings, Actions, General*, workflow permissions can stay
read-only: each job asks for the permissions it needs.
