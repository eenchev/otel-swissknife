## app

### What changed for you

- Import the Grafana dashboards again. In `job` and `instance`, **All** now means all processes of the role of the dashboard ([docs/dashboards.md](docs/dashboards.md)).

### New

- The dashboards show the role and the version of each process, and the rejected requests and the PII findings by signal. **Destination health** is a timeline with the names of the states.

### Fixed

- With **All** selected, a dashboard also showed the processes of the other roles, and the Go metrics of other programs in the same Prometheus.
- Panels had a wrong unit or two units on one axis, or did not use the **Destination** variable. A high rate of received items was red.
- On Main, the duplicate ratio of one analyzer had no data.
- `process_cpu_seconds_total` is now the CPU time of the process (Linux and macOS). Before, it changed only when the garbage collector ran.
