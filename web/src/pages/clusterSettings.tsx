// Settings of the Cluster page: the desired settings that Main publishes
// for the ingestors and the analyzers, and the state of each instance
// (docs/cluster.md).
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Select } from "../components/select";
import { ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import type { Desired, DesiredView, Preflight, SettingsChange } from "../lib/clusterTypes";
import { fmtTime } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import {
  preflightFailedView,
  type Published,
  publishSettings,
  settingsPath,
  type SettingsRole,
  States,
} from "./clusterPublish";
import { STATUS_POLL } from "./clusterShared";

export { versionText } from "./clusterPublish";

// Editor shows one settings document as JSON and publishes a new version.
// The cluster-wide settings of a role (role set) go through the preflight.
export function Editor(props: {
  path: string;
  role?: SettingsRole;
  doc: Desired;
  canEdit: boolean;
  onDone: () => void;
}): JSX.Element {
  const [text, setText] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [failed, setFailed] = useState<Extract<Published, { kind: "preflight" }> | null>(null);
  const [force, setForce] = useState<Preflight | null>(null);
  // The settings that the edit started from: a poll can bring a newer
  // version, and a publish over that one would undo the change in it.
  const [base, setBase] = useState<Desired | null>(null);
  const doc = base ?? props.doc;
  const shown = text ?? JSON.stringify(doc.settings, null, 2);
  const publish = async (): Promise<void> => {
    try {
      setErr(null);
      const settings: unknown = JSON.parse(shown);
      if (!props.role) {
        await api(props.path, { method: "PUT", body: { version: doc.version, settings } });
      } else {
        const res = await publishSettings(doc, settings, force ?? undefined, props.role);
        setForce(null);
        if (res.kind === "preflight") {
          setFailed(res);
          return;
        }
        if (res.kind === "stale") {
          setErr("Someone published first: reload the page and apply your change again.");
          return;
        }
      }
      setFailed(null);
      setText(null);
      setBase(null);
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
          setBase(doc);
          // The failed preflight was of the text before this edit.
          setFailed(null);
          setForce(null);
        }}
      />
      <ErrorBanner text={err} />
      {failed &&
        preflightFailedView(failed, () => {
          setForce(failed.preflight);
        })}
      {force && (
        <button class="danger" onClick={() => void publish()}>
          Publish version {doc.version + 1} anyway
        </button>
      )}
      {props.canEdit && (
        <div class="inline">
          <button class="primary" disabled={text === null} onClick={() => void publish()}>
            Publish version {doc.version + 1}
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
  const [chs, err] = usePoll(
    () => api<SettingsChange[]>("/cluster/settings/changes?limit=20"),
    [],
    STATUS_POLL,
    live,
  );
  if (err) {
    return <ErrorBanner text={err} />;
  }
  if (!chs) {
    return null;
  }
  if (chs.length === 0) {
    return <p class="hint">No changes yet: the processes use their config files.</p>;
  }
  return (
    <ul class="small">
      {chs.map((c) => (
        <li key={c.id}>
          {fmtTime(c.time)} · <span class="mono">{c.actor}</span> · {c.instance ?? "cluster"} v
          {c.version}: {(c.fields ?? []).join(", ") || "no change"}
          {c.forced &&
            ` · published anyway: ${(c.failing ?? []).join(", ") || "all said ok later"}`}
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
  const rows = v.instances ?? [];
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
        <div class="hint">
          response_mode, processors, sampling, service_attributes, self_metrics, telemetry. {who}
        </div>
        <Editor
          path="/cluster/settings"
          role="ingestor"
          doc={v.cluster}
          canEdit={v.editor}
          onDone={reload}
        />
      </div>
      <div class="card">
        <h2>Overrides of one ingestor</h2>
        <div class="hint mb-2">
          The <a href="#/pipeline?stage=receivers">Pipeline</a> page changes these for you:
          receivers and destinations by name with the changed fields, and blackholes to add. The{" "}
          <a href="#/cluster?tab=telemetry">Logs and metrics</a> tab changes self_metrics and
          telemetry.
        </div>
        <Overrides ids={rows.map((c) => c.instance)} canEdit={v.editor} onDone={reload} />
      </div>
      <AnalyzerSettings live={live} />
      <div class="card">
        <h2>Changes</h2>
        <Changes live={live} />
      </div>
    </div>
  );
}

// AnalyzerSettings are the detector settings of the analyzers: limits,
// duplicates and clock skew.
function AnalyzerSettings({ live }: { live: boolean }): JSX.Element | null {
  const [v, err, reload] = usePoll(
    () => api<DesiredView>(settingsPath("analyzer")),
    [],
    STATUS_POLL,
    live,
  );
  if (!v) {
    return err ? <ErrorBanner text={err} /> : null;
  }
  return (
    <div class="card">
      <h2>
        Analyzers
        <Help doc="cluster.md">
          The detector settings of the analyzers. Each analyzer applies a new version all or
          nothing; a rejected version keeps the previous settings.
        </Help>
      </h2>
      <States rows={v.instances ?? []} role="analyzer" />
      <div class="hint mt-3">
        limits, duplicates, clock_skew, service_attributes, self_metrics, telemetry.
      </div>
      <Editor
        path={settingsPath("analyzer")}
        role="analyzer"
        doc={v.cluster}
        canEdit={v.editor}
        onDone={reload}
      />
    </div>
  );
}
