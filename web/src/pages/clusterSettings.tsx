// Settings of the Cluster page: the desired settings that Main publishes
// for the ingestors, and the state of each ingestor (docs/cluster.md).
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Select } from "../components/select";
import { ErrorBanner, Loading, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import type { Convergence, Desired, DesiredView, SettingsChange } from "../lib/clusterTypes";
import { fmtTime } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import { STATUS_POLL } from "./clusterShared";

const pills: Record<string, string> = {
  applied: "ok",
  pending: "warn",
  rejected: "error",
  offline: "disabled",
};

/** versionText is the wanted and the applied versions of an ingestor. */
export function versionText(c: Convergence): string {
  const want = `${String(c.want_cluster_version)}.${String(c.want_instance_version)}`;
  const a = c.applied;
  return a ? `${want} (applied ${String(a.cluster_version)}.${String(a.instance_version)})` : want;
}

export function States({ rows }: { rows: Convergence[] }): JSX.Element {
  if (rows.length === 0) {
    return <p class="hint">No ingestor runs.</p>;
  }
  return (
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Ingestor</th>
            <th>State</th>
            <th title="cluster.instance versions">Version</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((c) => (
            <tr key={c.instance}>
              <td class="mono">{c.instance}</td>
              <td>
                <Pill state={pills[c.state] ?? "idle"}>{c.state}</Pill>
                {c.error && <div class="hint bad">{c.error}</div>}
              </td>
              <td class="small">{versionText(c)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Editor shows one settings document as JSON and publishes a new version.
function Editor(props: {
  path: string;
  doc: Desired;
  canEdit: boolean;
  onDone: () => void;
}): JSX.Element {
  const [text, setText] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const shown = text ?? JSON.stringify(props.doc.settings, null, 2);
  const publish = async (): Promise<void> => {
    try {
      setErr(null);
      const settings: unknown = JSON.parse(shown);
      await api(props.path, { method: "PUT", body: { version: props.doc.version, settings } });
      setText(null);
      props.onDone();
    } catch (e) {
      setErr(message(e));
    }
  };
  return (
    <div class="stack">
      <div class="hint">
        Version {props.doc.version}
        {props.doc.actor && ` · ${props.doc.actor} · ${fmtTime(props.doc.updated ?? "")}`}
      </div>
      <textarea
        class="mono"
        rows={8}
        aria-label="Settings as JSON"
        value={shown}
        disabled={!props.canEdit}
        onInput={(e) => {
          setText(inputValue(e));
        }}
      />
      <ErrorBanner text={err} />
      {props.canEdit && (
        <div class="inline">
          <button class="primary" disabled={text === null} onClick={() => void publish()}>
            Publish version {props.doc.version + 1}
          </button>
        </div>
      )}
    </div>
  );
}

function Overrides(props: { ids: string[]; canEdit: boolean; onDone: () => void }): JSX.Element {
  const [id, setId] = useState("");
  const cur = id !== "" ? id : (props.ids[0] ?? "");
  const [doc, err, reload] = usePoll(
    () =>
      cur ? api<Desired>(`/cluster/settings/${encodeURIComponent(cur)}`) : Promise.resolve(null),
    [cur],
    STATUS_POLL,
  );
  if (!cur) {
    return <p class="hint">No ingestor runs.</p>;
  }
  return (
    <div class="stack">
      <Select
        aria-label="Ingestor"
        value={cur}
        options={props.ids.map((x) => ({ value: x, label: x }))}
        onChange={setId}
      />
      {doc ? (
        <Editor
          key={cur}
          path={`/cluster/settings/${encodeURIComponent(cur)}`}
          doc={doc}
          canEdit={props.canEdit}
          onDone={() => {
            reload();
            props.onDone();
          }}
        />
      ) : err ? (
        <ErrorBanner text={err} />
      ) : (
        <Loading />
      )}
    </div>
  );
}

function Changes({ live }: { live: boolean }): JSX.Element | null {
  const [chs] = usePoll(
    () => api<SettingsChange[]>("/cluster/settings/changes?limit=20"),
    [],
    STATUS_POLL,
    live,
  );
  if (!chs || chs.length === 0) {
    return null;
  }
  return (
    <ul class="small">
      {chs.map((c) => (
        <li key={c.id}>
          {fmtTime(c.time)} · <span class="mono">{c.actor}</span> · {c.instance ?? "cluster"} v
          {c.version}: {(c.fields ?? []).join(", ") || "no change"}
        </li>
      ))}
    </ul>
  );
}

export function ClusterSettings({ live }: { live: boolean }): JSX.Element {
  const [v, err, reload] = usePoll(
    () => api<DesiredView>("/cluster/settings"),
    [],
    STATUS_POLL,
    live,
  );
  if (!v) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const rows = v.ingestors ?? [];
  const who = v.traffic_editor
    ? "You can change all settings."
    : v.editor
      ? "You can change the settings, but not switch receivers or destinations or inject faults."
      : "Read-only: you are not in shared_storage.settings_editors.";
  return (
    <div class="stack">
      <div class="card">
        <h2>
          Ingestors
          <Help doc="cluster.md">
            Main publishes the settings; each ingestor applies a new version all or nothing in one
            status interval. A rejected version keeps the previous settings.
          </Help>
        </h2>
        <States rows={rows} />
      </div>
      <div class="card">
        <h2>Cluster-wide settings</h2>
        <div class="hint">response_mode, processors, sampling, self_metrics. {who}</div>
        <Editor path="/cluster/settings" doc={v.cluster} canEdit={v.editor} onDone={reload} />
      </div>
      <div class="card">
        <h2>Overrides of one ingestor</h2>
        <div class="hint">
          receivers (disabled), destinations (disabled, timeout, compression, retry, queue, batch,
          faults).
        </div>
        <Overrides ids={rows.map((c) => c.instance)} canEdit={v.editor} onDone={reload} />
      </div>
      <div class="card">
        <h2>Changes</h2>
        <Changes live={live} />
      </div>
    </div>
  );
}
