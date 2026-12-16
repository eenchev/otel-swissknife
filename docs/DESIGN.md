# OTEL swissknife design

Status: v1.0 draft, 2026-12-16. **[guess]** marks assumptions still to confirm.

| Document | Covers (sections) |
|---|---|
| [Architecture](architecture.md) | what it is (1), components (2), receivers (2.1), pipeline (2.2), request lifecycle and bulk exports (2.5), stats (2.4) |
| [Requirements](requirements.md) | KISS, testing, speed (1a), performance targets (9) |
| [Forwarding](forwarding.md) | fan-out, primary passthrough, retries, load balancing (2.3) |
| [Capture](capture.md) | filter model (3), sampling (3a), buffering, retention, persistence (4) |
| [Checks](checks.md) | schema and semantic-convention checks on the live data |
| [Cardinality explorer](cardinality.md) | series per metric and the attributes behind them |
| [Trace view](trace-view.md) | waterfall, log and trace correlation, exemplars |
| [Protocol bridges](protocol-bridges.md) | Zipkin, Jaeger and Prometheus remote write converted to OTLP |
| [Fault injection](fault-injection.md) | per-destination latency, errors, timeouts and partial success |
| [Edit, resend and compose](resend-and-composer.md) | edit and resend captured data (3b), Composer for custom OTLP requests (3c) |
| [Web UI and API](ui-and-api.md) | screens, Preact, theme (6), REST/SSE API (5) |
| [Configuration](configuration.md) | config file and flags (7), runtime control of receivers and destinations (6a) |
| [Operations](operations.md) | deployment on laptop, Docker, Kubernetes (7a), own logs and metrics (7b) |
| [Decisions](decisions.md) | libraries (8), milestones (10), decision log (11) |
