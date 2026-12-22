## app

### What changed for you

- **Cluster** > **Settings** shows a revision for the settings of each ingestor
  and analyzer, in place of the version pair such as `0.0 (applied 0.0)`. The
  revision is a digest of the settings: the same settings have the same
  revision. Before the first publish, the page shows "config file only". See
  [Revisions](docs/cluster.md#revisions).
- An instance does not apply the same settings again when only their version
  changed.
- API: on Main, `POST /api/v1/pii/redact` answers `revision` in place of
  `version`.

### New

- The metric `otel_swissknife_settings_revision_info{revision}` on the
  ingestors and the analyzers, with a panel in their dashboards.
- API: `want_revision`, `applied.revision` and `rejected.revision` in the
  cluster settings, and `revision` in the settings documents and the changes.
