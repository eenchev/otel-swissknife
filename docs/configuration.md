# Configuration and runtime control

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 7. Configuration

Single YAML file (`--config`), env var expansion `${env:VAR}`, flags for the common things (`--grpc-listen`, `--http-listen`, `--ui-listen`, `--forward <url>` repeatable). Captures can be defined in config or created at runtime via UI/API; runtime ones survive restarts only when persistence is on. Destinations and receivers can also be changed at runtime (6a).

## 6a. Runtime control of receivers and destinations (decided)

Both can be switched from the UI while the proxy runs.

Receivers (gRPC, HTTP; possibly several listeners each):
- Enable / disable, change listen address, TLS and max message size.
- Disabling stops accepting new connections and drains in-flight requests (grace period, default 10 s), then closes the listener. Changing an address starts the new listener first, then drains the old one, so there is no gap.
- Guard: the UI warns before disabling the last enabled receiver, because exporters will start failing.

Destinations:
- Add, edit, remove, enable/disable (pause), and choose which one is primary.
- Pausing a mirror keeps its queue up to its limit, then drops and counts. Pausing or removing the primary makes the next enabled destination primary, or, if none, the proxy switches to sink mode and answers success; the UI shows this clearly.
- Edits build a new sender and swap it in atomically; the old one finishes in-flight sends and drains its queue (or drops it on remove, counted).
- A "test connection" button sends an empty export to the destination and shows the answer.

Implementation: a `runtime` manager owns the live set of receivers and senders behind an atomic snapshot; the pipeline reads the snapshot per request, so changes never lock the hot path.

Persistence of changes: runtime changes are written to a state file next to the config (`<config>.state.yaml`) **[guess]**, so they survive restart; a "reset to config file" action discards them. In Kubernetes the ConfigMap stays read-only, so the state file goes to `storage.dir` when set, otherwise changes are lost on restart and the UI says so.

Safety: the UI is localhost-only by default; once runtime control exists, enabling remote UI access requires a token (**[guess]**), since anyone with UI access can redirect telemetry.

API: `GET/POST/PUT/DELETE /api/v1/receivers[/{id}]`, `GET/POST/PUT/DELETE /api/v1/destinations[/{id}]`, `POST /api/v1/destinations/{id}/test`, `POST /api/v1/config/reset`.
