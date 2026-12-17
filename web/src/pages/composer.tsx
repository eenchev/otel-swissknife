// Compose a custom OTLP request, or edit captured data, and send it.
import { prettyJSON } from "../lib/codeFormat";
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { LintEditor } from "../components/lintEditor";
import { ErrorBanner, Seg } from "../components/ui";
import { api, message } from "../lib/api";
import { takeComposerLoad } from "../lib/compose";
import { otlpCheck } from "../lib/otlpCheck";
import { inputValue, usePoll } from "../lib/hooks";
import type { DestStatus, SendResult, Signal } from "../lib/types";
import { SIGNALS, isSignal } from "../lib/types";
import type { SendOptions } from "./sendOptions";
import { SendOptionsCard, defaultOptions, sendBody, targetText } from "./sendOptions";
import { ComposerSteps } from "./composerSteps";
import { LoadCard } from "./load";
import { Sends } from "./sends";

type Drafts = Record<string, { signal: Signal; otlp: string }>;

// The Send tool has three modes on one editor: send a request once, resend
// a captured item (the item fills the editor), or run the load generator.
type SendMode = "once" | "resend" | "load";
const MODES: [SendMode, string][] = [
  ["once", "Send once"],
  ["resend", "Resend"],
  ["load", "Load generator"],
];
const MODE_HINT: Record<SendMode, string> = {
  once: "Make a request and send it.",
  resend: "Edit a captured item and send it again. Open an item and click Edit & resend.",
  load: "Send the request again and again, at a rate, for a time.",
};

function useDests(live: boolean): DestStatus[] {
  const [d] = usePoll(() => api<{ destinations: DestStatus[] }>("/destinations"), [], 5000, live);
  return d?.destinations ?? [];
}

function ModeBar(props: { mode: SendMode; setMode: (m: SendMode) => void }): JSX.Element {
  return (
    <div class="inline">
      <Seg value={props.mode} options={MODES} onChange={props.setMode} label="Mode" />
      <span class="hint">{MODE_HINT[props.mode]}</span>
    </div>
  );
}

function loadDrafts(): Drafts {
  return JSON.parse(localStorage.getItem("osk-drafts") ?? "{}") as Drafts;
}

interface Editor {
  signal: Signal;
  kind: string;
  text: string;
  origin: "composer" | "resend";
}

function DraftPicker(props: {
  drafts: Drafts;
  onLoad: (d: { signal: Signal; otlp: string }) => void;
}): JSX.Element | null {
  const names = Object.keys(props.drafts);
  if (!names.length) {
    return null;
  }
  return (
    <select
      aria-label="Load a draft"
      value=""
      onChange={(e) => {
        const d = props.drafts[inputValue(e)];
        if (d) {
          props.onLoad(d);
        }
      }}
    >
      <option value="">load draft…</option>
      {names.map((n) => (
        <option key={n}>{n}</option>
      ))}
    </select>
  );
}

function TemplatePicker(props: {
  ed: Editor;
  kinds: string[];
  load: (signal: Signal, kind: string) => void;
}): JSX.Element {
  const { ed, load } = props;
  return (
    <>
      <select
        aria-label="Signal"
        value={ed.signal}
        onChange={(e) => {
          const s = inputValue(e);
          if (isSignal(s)) {
            load(s, "");
          }
        }}
      >
        {SIGNALS.map((x) => (
          <option key={x}>{x}</option>
        ))}
      </select>
      <select
        aria-label="Template"
        value={ed.kind || props.kinds[0]}
        onChange={(e) => {
          load(ed.signal, inputValue(e));
        }}
      >
        {props.kinds.map((k) => (
          <option key={k} value={k}>
            template: {k}
          </option>
        ))}
      </select>
    </>
  );
}

function useTemplates(): [
  Record<string, string[]> | null,
  (sig: Signal, kind: string) => Promise<string>,
] {
  const [kinds, setKinds] = useState<Record<string, string[]> | null>(null);
  useEffect(() => {
    api<Record<string, string[]>>("/compose/templates").then(setKinds, () => undefined);
  }, []);
  const template = async (sig: Signal, kind: string): Promise<string> =>
    (await api<{ otlp: string }>(`/compose/template?signal=${sig}&kind=${kind}`)).otlp;
  return [kinds, template];
}

// CheckLine says while you type if the text is an OTLP/JSON request.
function CheckLine({ signal, text }: { signal: Signal; text: string }): JSX.Element | null {
  if (!text.trim()) {
    return null;
  }
  const c = otlpCheck(signal, text);
  return (
    <div class={"small check-line " + (c.ok ? "ok" : "bad")} role="status">
      {c.ok ? "✓ " : "✗ "}
      {c.text}
    </div>
  );
}

function EditorFooter(props: { saveDraft: () => void }): JSX.Element {
  const { saveDraft } = props;
  return (
    <div class="spread" style={{ marginTop: "6px" }}>
      <span class="hint">
        OTLP/JSON (hex trace/span ids). Placeholders:{" "}
        {"{{now}}, {{now-5s}}, {{trace_id}}, {{span_id}}, {{span_id:name}}, {{seq}}"}.
      </span>
      <span class="inline">
        <button class="ghost" onClick={saveDraft}>
          Save draft
        </button>
      </span>
    </div>
  );
}

function EditorCard(props: {
  ed: Editor;
  setEd: (e: Editor) => void;
  setError: (e: string | null) => void;
}): JSX.Element {
  const { ed, setEd, setError } = props;
  const [kinds, template] = useTemplates();
  const [drafts, setDrafts] = useState<Drafts>(loadDrafts);
  const load = (signal: Signal, kind: string): void => {
    template(signal, kind).then(
      (text) => {
        setEd({ signal, kind, text: prettyJSON(text), origin: "composer" });
      },
      (e: unknown) => {
        setError(message(e));
      },
    );
  };
  useEffect(() => {
    if (!ed.text) {
      load(ed.signal, "");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- first render only
  }, []);
  const saveDraft = (): void => {
    const name = prompt("Draft name");
    if (name) {
      const d = { ...drafts, [name]: { signal: ed.signal, otlp: ed.text } };
      localStorage.setItem("osk-drafts", JSON.stringify(d));
      setDrafts(d);
    }
  };
  return (
    <div class="card">
      <div class="head">
        <h3>
          {ed.origin === "resend" ? "Edit & resend captured data" : "Compose a custom OTLP request"}
        </h3>
        <div class="inline">
          <TemplatePicker ed={ed} kinds={kinds?.[ed.signal] ?? []} load={load} />
          <DraftPicker
            drafts={drafts}
            onLoad={(d) => {
              setEd({ ...ed, signal: d.signal, text: prettyJSON(d.otlp) });
            }}
          />
        </div>
      </div>
      <LintEditor
        lang="json"
        rows={26}
        label="OTLP/JSON request"
        value={ed.text}
        onInput={(text) => {
          setEd({ ...ed, text });
        }}
      />
      <CheckLine signal={ed.signal} text={ed.text} />
      <EditorFooter saveDraft={saveDraft} />
    </div>
  );
}

export function Composer({ live }: { live: boolean }): JSX.Element {
  const [loaded] = useState(takeComposerLoad);
  const [ed, setEd] = useState<Editor>({
    signal: loaded?.signal ?? "traces",
    kind: "",
    text: prettyJSON(loaded?.otlp ?? ""),
    origin: loaded ? "resend" : "composer",
  });
  const [opts, setOpts] = useState<SendOptions>(() => defaultOptions(!!loaded));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState<number | null>(null);
  const [mode, setMode] = useState<SendMode>(loaded ? "resend" : "once");
  const dests = useDests(live);
  const [results, , reloadResults] = usePoll(
    () => api<{ results: SendResult[] }>("/compose/results"),
    [],
    3000,
    live,
  );
  const target = targetText(opts);
  const send = async (): Promise<void> => {
    setError(null);
    const times = opts.repeat > 1 ? String(opts.repeat) + " times " : "";
    if (!confirm(`Send this ${ed.signal} request ${times}to ${target}?`)) {
      return;
    }
    setBusy(true);
    try {
      const r = await api<{ id: number }>("/compose/send", {
        method: "POST",
        body: sendBody(ed, opts),
      });
      setOpen(r.id);
      reloadResults();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  };
  return (
    <div class="split">
      <div class="stack">
        <ModeBar mode={mode} setMode={setMode} />
        <EditorCard ed={ed} setEd={setEd} setError={setError} />
        <ComposerSteps
          steps={opts.steps}
          setSteps={(steps) => {
            setOpts({ ...opts, steps });
          }}
          signal={ed.signal}
          direct={opts.route === "direct"}
        />
        {mode !== "load" && (
          <SendOptionsCard opts={opts} setOpts={setOpts} dests={dests}>
            <ErrorBanner text={error} />
            <div class="inline" style={{ marginTop: "12px" }}>
              <button class="primary" disabled={busy} onClick={() => void send()}>
                {busy ? "Sending…" : "Send"}
              </button>
              <span class="hint">
                to {target}
                <Help doc="resend-and-composer.md">
                  Requests carry the header x-otel-swissknife-resend, so the proxy never captures
                  its own replays.
                </Help>
              </span>
            </div>
          </SendOptionsCard>
        )}
        {mode === "load" && (
          <LoadCard body={() => sendBody(ed, opts)} target={target} live={live} />
        )}
      </div>
      <Sends list={results?.results ?? []} open={open} setOpen={setOpen} />
    </div>
  );
}
