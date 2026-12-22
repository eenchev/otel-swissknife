// Settings of the Cluster page: the desired settings that Main publishes
// for the ingestors and the analyzers, and the state of each instance
// (docs/cluster.md).
import type { JSX } from "preact";
import { useContext, useState } from "preact/hooks";

import { ManagedSections } from "../components/managed";
import { Help } from "../components/popover";
import { Select } from "../components/select";
import { Banner, ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import type { Desired, DesiredView, Preflight, SettingsChange } from "../lib/clusterTypes";
import { fmtTime } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import {
  preflightFailedView,
  type Published,
  publishSettings,
  Revision,
  settingsPath,
  type SettingsRole,
  States,
} from "./clusterPublish";
import { type Refresh, STATUS_POLL } from "./clusterShared";

/** DocHead tells the revision of a settings document and who published it. */
function DocHead({ doc, clusterWide }: { doc: Desired; clusterWide: boolean }): JSX.Element {
  if (doc.version === 0) {
    return (
      <div class="hint">
        {clusterWide
          ? "Nothing is published: the config files apply."
          : "No overrides are published."}
      </div>
    );
  }
  return (
    <div class="hint">
      Revision <Revision rev={doc.revision ?? ""} />
      {doc.actor && ` · ${doc.actor} · ${fmtTime(doc.updated ?? "")}`}
    </div>
  );
}

// Editor shows one settings document as JSON and publishes a new one.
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
  // The settings that the edit started from: a poll can bring a newer
  // version, and a publish over that one would undo the change in it.
  const [base, setBase] = useState<Desired | null>(null);
  const doc = base ?? props.doc;
  const shown = text ?? JSON.stringify(doc.settings, null, 2);
  const publish = async (force?: Preflight): Promise<void> => {
    try {
      setErr(null);
      const settings: unknown = JSON.parse(shown);
      if (!props.role) {
        await api(props.path, { method: "PUT", body: { version: doc.version, settings } });
      } else {
        const res = await publishSettings(doc, settings, force, props.role);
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
      <DocHead doc={props.doc} clusterWide={props.role !== undefined} />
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
        }}
      />
      <ErrorBanner text={err} />
      {failed &&
        preflightFailedView(failed, () => {
          void publish(failed.preflight);
        })}
      {props.canEdit && (
        <div class="inline">
          <button class="primary" disabled={text === null} onClick={() => void publish()}>
            Publish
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

function Changes({ live, every }: Refresh): JSX.Element | null {
  const [chs, err] = usePoll(
    () => api<SettingsChange[]>("/cluster/settings/changes?limit=20"),
    [],
    every,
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
          {fmtTime(c.time)} · <span class="mono">{c.actor}</span> · {c.instance ?? "cluster"}
          {c.revision && (
            <>
              {" "}
              · <Revision rev={c.revision} />
            </>
          )}
          : {(c.fields ?? []).join(", ") || "no change"}
          {c.forced &&
            ` · published anyway: ${(c.failing ?? []).join(", ") || "all said ok later"}`}
        </li>
      ))}
    </ul>
  );
}

/** ManagedNote names the settings that only the OpAMP server can change. */
function ManagedNote(): JSX.Element | null {
  const managed = useContext(ManagedSections);
  return managed.length === 0 ? null : (
    <Banner>
      Managed by OpAMP: {managed.join(", ")}. Main refuses a publish that changes them: change them
      on the OpAMP server. <a href="#/settings">Show the OpAMP client</a>
    </Banner>
  );
}

export function ClusterSettings({ live, every }: Refresh): JSX.Element {
  const [v, err, reload] = usePoll(() => api<DesiredView>("/cluster/settings"), [], every, live);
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
      <ManagedNote />
      <div class="card">
        <h2>
          Ingestors
          <Help doc="cluster.md">
            Main publishes the settings; each ingestor applies them all or nothing in one status
            interval. The revision identifies the settings of an ingestor: the cluster-wide ones and
            its overrides. The same settings have the same revision. Rejected settings change
            nothing.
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
      <AnalyzerSettings live={live} every={every} />
      <div class="card">
        <h2>Changes</h2>
        <Changes live={live} every={every} />
      </div>
    </div>
  );
}

// AnalyzerSettings are the detector settings of the analyzers: limits,
// duplicates and clock skew.
function AnalyzerSettings({ live, every }: Refresh): JSX.Element | null {
  const [v, err, reload] = usePoll(
    () => api<DesiredView>(settingsPath("analyzer")),
    [],
    every,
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
          The detector settings of the analyzers. Each analyzer applies them all or nothing;
          rejected settings change nothing.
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
