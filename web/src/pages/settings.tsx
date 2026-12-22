// Receivers and saving the live config back to the config file.
import type { JSX } from "preact";
import { askConfirm } from "../components/dialog";
import { useState } from "preact/hooks";

import { Help, More } from "../components/popover";
import { Banner, ErrorBanner, Loading, Pill } from "../components/ui";
import { APIError, api, message } from "../lib/api";
import { ofIngestor, onMain } from "../lib/features";
import { inputValue, usePoll } from "../lib/hooks";
import { OverrideState } from "./clusterPublish";
import { KafkaReceiverCard } from "./kafkaFields";
import { OpAMPClientCard } from "./opampClient";
import { OffReceivers, ReceiverCard, configured } from "./receiverInfo";
import { ReceiverSummary, receiverTitle } from "./receiverSummary";
import { ServiceCard } from "./serviceAttrs";
import type { OpAMPAgents } from "../lib/opampTypes";
import type { ConfigFile, ReceiverStatus } from "../lib/types";

// Receivers are the receiver cards, and the receivers that are off.
export function Receivers({ live }: { live: boolean }): JSX.Element {
  const [data, err, reload] = usePoll(
    () => api<{ receivers: ReceiverStatus[] }>(ofIngestor("/receivers")),
    [],
    3000,
    live,
  );
  const [editing, setEditing] = useState<string | null>(null);
  const [saved, setSaved] = useState(0);
  if (!data) {
    return <Loading />;
  }
  const changed = (): void => {
    setSaved(saved + 1);
    reload();
  };
  const on = data.receivers.filter(configured);
  const done = (): void => {
    setEditing(null);
    changed();
  };
  const cancel = (): void => {
    setEditing(null);
  };
  const off = data.receivers.filter((r) => !configured(r)).map((r) => r.kind);
  return (
    <div class="stack">
      <ErrorBanner text={err} />
      <OverrideState saved={saved} />
      <div class="card-grid">
        {on.map((r) => {
          if (editing !== r.kind) {
            return (
              <ReceiverSummary
                key={r.kind}
                r={r}
                title={receiverTitle(r.kind)}
                onEdit={() => {
                  setEditing(r.kind);
                }}
                onDone={changed}
              />
            );
          }
          return r.kind === "kafka" ? (
            <KafkaReceiverCard key={r.kind} r={r} onDone={done} onCancel={cancel} />
          ) : (
            <ReceiverCard key={r.kind} r={r} onDone={done} onCancel={cancel} />
          );
        })}
      </div>
      <OffReceivers kinds={off} />
    </div>
  );
}

// Settings are the service name and the config file, and how to turn OpAMP
// on when it is off. The receivers are on the Pipeline page, and the own logs
// and metrics on the Health page (on Main, the Cluster page).
export function Settings({ live }: { live: boolean }): JSX.Element {
  const [opamp] = usePoll(() => api<OpAMPAgents>("/opamp/agents"), [], 5000, live);
  return (
    <div class="stack">
      {/* When the OpAMP server is on, the Agents page shows it. */}
      {opamp && !opamp.enabled && <OffReceivers kinds={["opamp"]} />}
      <OpAMPClientCard live={live} />
      <ServiceCard live={live} />
      {/* The file of Main has no pipeline: it is on the Cluster page. */}
      {!onMain() && (
        <ConfigFileCard
          live={live}
          onReloaded={() => {
            location.reload();
          }}
        />
      )}
    </div>
  );
}

interface Msg {
  ok: boolean;
  text: string;
  conflict?: boolean;
}

function FileState({ st }: { st: ConfigFile }): JSX.Element {
  if (st.changed_on_disk) {
    return <Pill state="error">changed on disk</Pill>;
  }
  if (st.modified) {
    return <Pill state="warn">unsaved changes</Pill>;
  }
  return <Pill state="ok">{st.autosave ? "saved (autosave)" : "saved"}</Pill>;
}

// AutosaveToggle turns autosave on or off; the file keeps the setting.
function AutosaveToggle(props: { st: ConfigFile; onDone: () => void }): JSX.Element {
  const { st } = props;
  const [error, setError] = useState<string | null>(null);
  const toggle = (enabled: boolean): void => {
    setError(null);
    api("/config/autosave", { method: "PUT", body: { enabled } }).then(
      props.onDone,
      (e: unknown) => {
        setError(message(e));
      },
    );
  };
  return (
    <div>
      <label class="check">
        <input
          type="checkbox"
          role="switch"
          class="switch"
          checked={st.autosave}
          disabled={!st.path || !st.writable}
          onChange={(e) => {
            toggle(e.currentTarget.checked);
          }}
        />{" "}
        autosave: write every change in the UI to the file right away
      </label>
      {st.autosave_error && (
        <Banner error>The last autosave failed: {st.autosave_error}. Save or reload below.</Banner>
      )}
      <ErrorBanner text={error} />
    </div>
  );
}

function Diff({ st }: { st: ConfigFile }): JSX.Element {
  return (
    <pre class="json diff">
      {st.diff.map((l, i) => (
        <div key={i} class={{ "+": "add", "-": "del", " ": "" }[l.op]}>
          {l.op} {l.text}
        </div>
      ))}
    </pre>
  );
}

function MsgBanner(props: {
  msg: Msg;
  save: (force: boolean) => void;
  discard: () => void;
}): JSX.Element {
  const { msg } = props;
  return (
    <div class={msg.ok ? "banner ok" : "banner error"}>
      {msg.text}
      {msg.conflict && (
        <>
          {" "}
          <button
            class="ghost"
            onClick={() => {
              props.save(true);
            }}
          >
            Overwrite anyway
          </button>{" "}
          <button class="ghost" onClick={props.discard}>
            Reload from file
          </button>
        </>
      )}
    </div>
  );
}

function useFileActions(
  path: string,
  onDone: () => void,
): [Msg | null, (force: boolean, st: ConfigFile) => void, () => void] {
  const [msg, setMsg] = useState<Msg | null>(null);
  const run = (fn: () => Promise<unknown>, done: string): void => {
    setMsg(null);
    fn().then(
      () => {
        setMsg({ ok: true, text: done });
        onDone();
      },
      (e: unknown) => {
        setMsg({
          ok: false,
          text: message(e),
          conflict: e instanceof APIError && e.status === 409,
        });
      },
    );
  };
  const save = (force: boolean, st: ConfigFile): void => {
    const body = { path: st.path ? "" : path, force };
    run(
      () => api("/config/save", { method: "POST", body }),
      "Saved. The previous version is kept as .bak.",
    );
  };
  const discard = (): void => {
    run(() => api("/config/reload", { method: "POST", body: {} }), "Reloaded from the file.");
  };
  return [msg, save, discard];
}

interface ButtonsProps {
  st: ConfigFile;
  canSave: boolean;
  save: (force: boolean) => void;
  discard: () => void;
  showDiff: boolean;
  setShowDiff: (v: boolean) => void;
}

// FileButtons: Save is the one main action. Show changes stays beside it;
// the other actions are in the ⋯ menu.
function FileButtons(props: ButtonsProps): JSX.Element {
  const { st, canSave, save, discard, showDiff, setShowDiff } = props;
  const changes = st.diff.filter((l) => l.op !== " ").length;
  return (
    <div class="inline">
      <button
        class="primary"
        disabled={!canSave}
        onClick={() => {
          save(false);
        }}
      >
        Save to config file
      </button>
      <button
        class="ghost"
        disabled={!changes}
        onClick={() => {
          setShowDiff(!showDiff);
        }}
      >
        {showDiff ? "Hide" : "Show"} changes ({changes})
      </button>
      <More
        actions={[
          st.path &&
            st.modified && {
              label: "Discard (reload from file)",
              danger: true,
              onClick: () => {
                void askConfirm({
                  title: "Discard the UI changes?",
                  text: "Receivers and destinations load again from the file.",
                  ok: "Discard",
                  danger: true,
                }).then((yes) => {
                  if (yes) {
                    discard();
                  }
                });
              },
            },
          {
            label: "Download (secrets redacted)",
            href: "/api/v1/config/file/download",
            title:
              "The file as Save writes it, with the UI changes. Secret values are replaced by <redacted>.",
          },
        ]}
      />
    </div>
  );
}

export function ConfigFileCard(props: { live: boolean; onReloaded: () => void }): JSX.Element {
  const [st, err, reload] = usePoll(() => api<ConfigFile>("/config/file"), [], 3000, props.live);
  const [path, setPath] = useState("");
  const [showDiff, setShowDiff] = useState(false);
  const [msg, saveFile, discard] = useFileActions(path, () => {
    reload();
    props.onReloaded();
  });
  if (!st) {
    return <div class="card">{err ? <ErrorBanner text={err} /> : "Loading…"}</div>;
  }
  const save = (force: boolean): void => {
    saveFile(force, st);
  };
  const canSave = st.modified && (st.path ? st.writable : path !== "");
  return (
    <div class="card">
      <div class="head">
        <h2>
          Configuration file
          <Help doc="config-reload.md">
            Receivers, the response mode and destinations load from the file and can be edited in
            the UI. Saving writes them back, keeping comments and {"${env:VAR}"} references, and
            keeps the previous file as .bak. Captures and other settings are not changed.
          </Help>
        </h2>
        {st.path && <FileState st={st} />}
      </div>
      <div class="stack">
        {st.path ? (
          <>
            <div>
              File: <span class="mono">{st.path}</span>
            </div>
            <AutosaveToggle st={st} onDone={reload} />
          </>
        ) : (
          <label class="field">
            Started without --config. Save to
            <input
              class="mono"
              value={path}
              placeholder="otel-swissknife.yaml"
              onInput={(e) => {
                setPath(inputValue(e));
              }}
            />
          </label>
        )}
        {st.path && !st.writable && (
          <Banner>
            Save is not available: {st.reason}. Download the YAML and apply it yourself (for example
            to the ConfigMap or Helm values); UI changes last until restart.
          </Banner>
        )}
        {msg && <MsgBanner msg={msg} save={save} discard={discard} />}
        <FileButtons
          st={st}
          canSave={canSave}
          save={save}
          discard={discard}
          showDiff={showDiff}
          setShowDiff={setShowDiff}
        />
        {showDiff && <Diff st={st} />}
      </div>
    </div>
  );
}
