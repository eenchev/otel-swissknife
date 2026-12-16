# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first, below `## Unreleased`. Every
section begins with `### What changed for you`; `### New` and `### Fixed`
follow when they have lines.

## Unreleased

### What changed for you

Nothing; you can upgrade without changes.

### New

- First release: an OTLP proxy (gRPC and HTTP) that forwards to one or more
  destinations, with a web UI for per-signal stats and filtered captures.
- Container image `ghcr.io/eenchev/otel-swissknife` for linux/amd64 and
  linux/arm64, and binaries for Linux, macOS and Windows.
- Helm chart `oci://ghcr.io/eenchev/charts/otel-swissknife`.
