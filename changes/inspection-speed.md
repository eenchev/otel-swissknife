## app

### New

- `make perf` measures a standalone process and a cluster under load ([docs/performance.md](docs/performance.md#load-measurements)).

### Fixed

- The inspection no longer makes the forwarding of large requests slower, and the search for sensitive data is about 5 times faster ([docs/performance.md](docs/performance.md#load-measurements)).
- The inspection queue now has a limit of 64 MiB too. Before, thousands of large requests could use all the memory. Requests over the limit are forwarded and count as **Not inspected** ([docs/health.md](docs/health.md)).
