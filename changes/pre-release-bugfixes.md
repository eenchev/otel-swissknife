## app

### Fixed

- `telemetry.metrics.prometheus.path` and `config.reload.path` with `/`, `/livez`, `/readyz`, `/leaderz` or a path with braces give a clear error at the start. Before, SwissKnife stopped with a panic.
- `otel_swissknife_api_requests_total` counts a request to an unknown path under `/api/` with the area `other`. Before, the area was empty.
- The step editor (Pipeline > Transforms) no longer breaks the page when you choose the Profiles signal. Profiles have no OTTL steps, so the list does not offer them.
- In a distributed setup, the Duplicates view shows the number of items in memory. Before, it was always 0.
