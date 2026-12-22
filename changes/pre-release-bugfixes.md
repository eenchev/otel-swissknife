## app

### Fixed

- `telemetry.metrics.prometheus.path` and `config.reload.path` with `/`, `/livez`, `/readyz`, `/leaderz` or a path with braces give a clear error at the start. Before, SwissKnife stopped with a panic.
- `otel_swissknife_api_requests_total` counts a request to an unknown path under `/api/` with the area `other`. Before, the area was empty.
- The step editor (Pipeline > Transforms) no longer breaks the page when you choose the Profiles signal. Profiles have no OTTL steps, so the list does not offer them.
- Main shows the settings that the analyzers use for the duplicate and the clock-skew detector. Before, the pages always showed 0 in a distributed setup.
- The OpAMP client tells the server when a process that was not ready at its start becomes ready.
