# Configuration and runtime control

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 7. Configuration

Single YAML file (`--config`), env var expansion `${env:VAR}`, flags for the common things (`--grpc-listen`, `--http-listen`, `--ui-listen`, `--forward <url>` repeatable). Captures can be defined in config or created at runtime via UI/API; runtime ones survive restarts only when persistence is on. Receivers and destinations come from this file and can then be edited in the UI and saved back to it (6a).

## 6a. Runtime control of receivers and destinations (decided)

Both can be switched from the UI while the proxy runs.

Receivers (gRPC, HTTP; possibly several listeners each):
- Enable / disable, change listen address, TLS and max message size.
- Disabling stops accepting new connections and drains in-flight requests (grace period, default 10 s), then closes the listener. Changing an address starts the new listener first, then drains the old one, so there is no gap.
- Guard: the UI warns before disabling the last enabled receiver, because exporters will start failing.

Destinations:
- Add, edit, remove, enable/disable (pause), and choose which one is primary.
- Pausing a mirror keeps its queue up to its limit, then drops and counts. Pausing or removing the primary makes the next enabled destination primary, or, if none, the proxy falls back to an implicit black hole (2.3) and answers success; the UI shows this clearly.
- Edits build a new sender and swap it in atomically; the old one finishes in-flight sends and drains its queue (or drops it on remove, counted).
- A "test connection" button sends an empty export to the destination and shows the answer.

Implementation: a `runtime` manager owns the live set of receivers and senders behind an atomic snapshot; the pipeline reads the snapshot per request, so changes never lock the hot path.

Source and persistence (decided): receivers and destinations are **loaded from the config file** at start, then editable in the UI, with an option to **save back to the file**.
- UI edits apply live but are unsaved at first. The UI marks the config as "modified", shows a diff against the file, and offers **Save to config file** and **Discard (reload from file)**.
- Save writes the YAML atomically (temp file + rename) and keeps the previous version as `<config>.bak`. It edits the YAML node tree (`yaml.v3`), so comments, ordering and `${env:VAR}` references are kept; expanded secret values are never written to the file.
- **Autosave** (off by default): a checkbox in the UI or `config: { autosave: true }` in the file saves every change to receivers, destinations and the response mode right after it is applied, with the same `.bak` and comment-keeping rules. Toggling it saves immediately, so the file remembers the setting. Autosave never overwrites edits made to the file on disk; it stops on that conflict and the UI shows why (`autosave_error`) until you save or reload. A failed autosave does not undo the live change.
- If the file changed on disk since it was loaded, Save shows the conflict and asks to overwrite or reload.
- Read-only file (e.g. a Kubernetes ConfigMap or a read-only mount): Save is disabled with the reason shown, and **Download YAML** gives the edited config to apply yourself (e.g. into the ConfigMap or Helm values). Changes then last until restart.
- Without `--config` (flags only), Save asks for a path and writes a new file.

Safety: the UI is localhost-only by default; once runtime control exists, enabling remote UI access requires a token (**[guess]**), since anyone with UI access can redirect telemetry.

API: `GET /api/v1/receivers`, `PUT /api/v1/receivers/{kind}`, `GET/POST /api/v1/destinations`, `PUT/DELETE /api/v1/destinations/{name}`, `POST /api/v1/destinations/{name}/{action}`, `GET /api/v1/config/file` (file status: path, writable or why not, modified, diff against the file, autosave on/off and last autosave error), `POST /api/v1/config/save`, `POST /api/v1/config/reload`, `PUT /api/v1/config/autosave` (`{"enabled": true|false}`), `GET /api/v1/config` (export of the effective config, secrets redacted).
