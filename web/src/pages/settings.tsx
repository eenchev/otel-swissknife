// Receivers and saving the live config back to the config file.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Banner, ErrorBanner, Loading, Pill } from "../components/ui";
import { APIError, api, message } from "../lib/api";
import { inputValue, usePoll } from "../lib/hooks";
import { FROM_FILE, KafkaReceiverCard } from "./kafkaFields";
import type { ConfigFile, ReceiverStatus } from "../lib/types";

export function Settings({ live }: { live: boolean }): JSX.Element {
  const [data, err, reload] = usePoll(
    () => api<{ receivers: ReceiverStatus[] }>("/receivers"),
    [],
    3000,
    live,
  );
  if (!data) {
    return <Loading />;
  }
  return (
    <div class="stack">
      <ErrorBanner text={err} />
      <div class="row top">
        {data.receivers.map((r) =>
          r.kind === "kafka" ? (
            <KafkaReceiverCard key={r.kind} r={r} onDone={reload} />
          ) : (
            <ReceiverCard key={r.kind} r={r} onDone={reload} />
          ),
        )}
      </div>
      <ConfigFileCard live={live} onReloaded={reload} />
    </div>
  );
}

export function UnsavedBanner({ live }: { live: boolean }): JSX.Element | null {
  const [st] = usePoll(() => api<ConfigFile>("/config/file"), [], 5000, live);
  if (st?.autosave_error) {
    return (
      <Banner error>
        Autosave failed: {st.autosave_error}. <a href="#/settings">Review and save</a>
      </Banner>
    );
  }
  if (!st?.modified) {
    return null;
  }
  return (
    <Banner>
      Receivers or destinations differ from{" "}
      {st.path ? <span class="mono">{st.path}</span> : "the config file"}.{" "}
      <a href="#/settings">Review and save</a>
    </Banner>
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
      {st.path && (
        <button
          disabled={!st.modified}
          onClick={() => {
            if (
              confirm("Discard the UI changes and reload receivers and destinations from the file?")
            ) {
              discard();
            }
          }}
        >
          Discard (reload from file)
        </button>
      )}
      <button
        class="ghost"
        disabled={!changes}
        onClick={() => {
          setShowDiff(!showDiff);
        }}
      >
        {showDiff ? "Hide" : "Show"} changes ({changes})
      </button>
      <a class="btn" href="/api/v1/config?download=1">
        Download YAML
      </a>
      <a class="btn" href="/metrics" target="_blank">
        Prometheus /metrics
      </a>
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
        <h3>Configuration file</h3>
        {st.path && <FileState st={st} />}
      </div>
      <div class="stack">
        <div class="hint">
          Receivers, the response mode and destinations load from the file and can be edited in the
          UI. Saving writes them back, keeping comments and {"${env:VAR}"} references, and keeps the
          previous file as .bak. Captures and other settings are not changed.
        </div>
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
              placeholder="/etc/otel-swissknife/config.yaml"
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

function HTTPPaths(): JSX.Element {
  return (
    <div class="hint" style={{ marginTop: "8px" }}>
      Paths: /v1/traces, /v1/metrics, /v1/logs · protobuf or JSON · gzip
      <br />
      Bridges to OTLP: Zipkin v2 JSON /api/v2/spans · Jaeger Thrift /api/traces · Prometheus remote
      write /api/v1/write
    </div>
  );
}

const RECEIVERS: Record<string, { title: string; placeholder: string }> = {
  grpc: { title: "OTLP/gRPC receiver (also Jaeger gRPC)", placeholder: "0.0.0.0:4317" },
  http: { title: "OTLP/HTTP receiver", placeholder: "0.0.0.0:4318" },
  arrow: { title: "OTel Arrow receiver (also OTLP/gRPC)", placeholder: "0.0.0.0:4319" },
  jaeger_compact: { title: "Jaeger agent UDP, compact Thrift", placeholder: "0.0.0.0:6831" },
  jaeger_binary: { title: "Jaeger agent UDP, binary Thrift", placeholder: "0.0.0.0:6832" },
};

function ReceiverCard({ r, onDone }: { r: ReceiverStatus; onDone: () => void }): JSX.Element {
  const [max, setMax] = useState(String(r.config.max_request_mib));
  const [error, setError] = useState<string | null>(null);
  const apply = (disabled: boolean): void => {
    setError(null);
    const body = { listen: r.config.listen, max_request_mib: Number(max), disabled };
    api(`/receivers/${r.kind}`, { method: "PUT", body }).then(onDone, (e: unknown) => {
      setError(message(e));
      onDone();
    });
  };
  const udp = r.kind.startsWith("jaeger_");
  const info = RECEIVERS[r.kind] ?? { title: r.kind, placeholder: "" };
  return (
    <div class="card">
      <div class="head">
        <h3>{info.title}</h3>
        {r.running ? (
          <Pill state="ok">listening on {r.address}</Pill>
        ) : (
          <Pill state={r.error ? "error" : "disabled"}>{r.error ? "error" : "off"}</Pill>
        )}
      </div>
      {!r.config.listen ? (
        <div class="empty">
          Not in the config file. To use it, set <code>receivers.{r.kind}.listen</code> (for example{" "}
          <code>{info.placeholder}</code>) and reload the config.
        </div>
      ) : (
        <ReceiverForm r={r} udp={udp} max={max} setMax={setMax} error={error} apply={apply} />
      )}
      {r.kind === "http" && <HTTPPaths />}
    </div>
  );
}

function ReceiverForm(props: {
  r: ReceiverStatus;
  udp: boolean;
  max: string;
  setMax: (v: string) => void;
  error: string | null;
  apply: (disabled: boolean) => void;
}): JSX.Element {
  const { r, udp, max, setMax, error, apply } = props;
  return (
    <>
      <div class="form-grid">
        <label class="field">
          Listen address
          <input class="mono" value={r.config.listen} disabled title={FROM_FILE} />
        </label>
        <label class="field" hidden={udp}>
          Max request (MiB)
          <input
            type="number"
            value={max}
            onInput={(e) => {
              setMax(inputValue(e));
            }}
          />
        </label>
      </div>
      <div class="hint">{FROM_FILE}</div>
      {(error ?? r.error) && (
        <div class="banner error" style={{ marginTop: "10px" }}>
          {error ?? r.error}
        </div>
      )}
      <div class="inline" style={{ marginTop: "12px" }}>
        <button
          class="primary"
          onClick={() => {
            apply(false);
          }}
        >
          {r.running ? "Apply & restart" : "Start"}
        </button>
        {r.running && (
          <button
            onClick={() => {
              apply(true);
            }}
          >
            Stop
          </button>
        )}
      </div>
    </>
  );
}
