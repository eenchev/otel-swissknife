// Compose a custom OTLP request, or edit captured data, and send it.
import { prettyJSON } from "../lib/codeFormat";
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { LintEditor } from "../components/lintEditor";
import { ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import { takeComposerLoad } from "../lib/compose";
import { otlpCheck } from "../lib/otlpCheck";
import { usePoll } from "../lib/hooks";
import type { ComposeLoad, DestStatus, SendResult, Signal } from "../lib/types";
import type { SendOptions } from "./sendOptions";
import { SendOptionsCard, defaultOptions, sendBody, targetText } from "./sendOptions";
import { ComposerSteps } from "./composerSteps";
import { LoadCard } from "./load";
import { Sends } from "./sends";
import { type SendMode, sendHref } from "../lib/sendMode";
import { ReplayTab, ResendTab, SendTabs } from "./sendTabs";
import { Select } from "../components/select";

type Drafts = Record<string, { signal: Signal; otlp: string }>;

function useDests(live: boolean): DestStatus[] {
  const [d] = usePoll(() => api<{ destinations: DestStatus[] }>("/destinations"), [], 5000, live);
  return d?.destinations ?? [];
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
  signal: Signal;
  onLoad: (d: { signal: Signal; otlp: string }) => void;
}): JSX.Element | null {
  const names = Object.keys(props.drafts).filter((n) => props.drafts[n]?.signal === props.signal);
  if (!names.length) {
    return null;
  }
  return (
    <Select
      aria-label="Load a draft"
      value=""
      options={[{ value: "", label: "load draft…" }, ...names.map((n) => ({ value: n, label: n }))]}
      onChange={(v) => {
        const d = props.drafts[v];
        if (d) {
          props.onLoad(d);
        }
      }}
    />
  );
}

function TemplatePicker(props: {
  ed: Editor;
  kinds: string[];
  load: (signal: Signal, kind: string) => void;
}): JSX.Element {
  const { ed, load } = props;
  return (
    <Select
      aria-label="Template"
      value={ed.kind || (props.kinds[0] ?? "")}
      options={props.kinds.map((k) => ({ value: k, label: "template: " + k }))}
      onChange={(v) => {
        load(ed.signal, v);
      }}
    />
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
        <h2>
          {ed.origin === "resend" ? "Edit & resend captured data" : "Compose a custom OTLP request"}
        </h2>
        <div class="inline">
          <TemplatePicker ed={ed} kinds={kinds?.[ed.signal] ?? []} load={load} />
          <DraftPicker
            drafts={drafts}
            signal={ed.signal}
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
        copy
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

// SendRow holds the one primary action: Send.
function SendRow(props: {
  busy: boolean;
  target: string;
  noTarget: boolean; // direct route with no destination chosen
  send: () => void;
}): JSX.Element {
  return (
    <div class="inline" style={{ marginTop: "12px" }}>
      <button class="primary" disabled={props.busy || props.noTarget} onClick={props.send}>
        {props.busy ? "Sending…" : "Send"}
      </button>
      <span class="hint">
        to {props.target}
        <Help doc="resend-and-composer.md">
          Requests carry the header x-otel-swissknife-resend, so the proxy never captures its own
          replays.
        </Help>
      </span>
    </div>
  );
}

function editorOf(signal: Signal, l: ComposeLoad | null): Editor {
  return {
    signal: l?.signal ?? signal,
    kind: "",
    text: prettyJSON(l?.otlp ?? ""),
    origin: l ? "resend" : "composer",
  };
}

// useSend sends the request of the editor and lists the sends.
function useSend(live: boolean, ed: Editor, opts: SendOptions) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState<number | null>(null);
  const [results, , reloadResults] = usePoll(
    () => api<{ results: SendResult[] }>("/compose/results"),
    [],
    3000,
    live,
  );
  const send = async (): Promise<void> => {
    setError(null);
    const times = opts.repeat > 1 ? String(opts.repeat) + " times " : "";
    if (!confirm(`Send this ${ed.signal} request ${times}to ${targetText(opts)}?`)) {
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
  return { busy, error, setError, open, setOpen, results: results?.results ?? [], send };
}

interface ComposerProps {
  live: boolean;
  signal: Signal;
  mode?: SendMode;
  capture?: string | null;
}

// Composer is the Send page. It sends one signal: the signal of the
// sidebar. Its tabs share one request: Load sends the request of Compose.
export function Composer({
  live,
  signal,
  mode = "compose",
  capture = null,
}: ComposerProps): JSX.Element {
  const [loaded] = useState(takeComposerLoad);
  const [ed, setEd] = useState<Editor>(() => editorOf(signal, loaded));
  const [opts, setOpts] = useState<SendOptions>(() => defaultOptions(!!loaded));
  const dests = useDests(live);
  const target = targetText(opts);
  const noTarget = opts.route === "direct" && !opts.dest;
  const { busy, error, setError, open, setOpen, results, send } = useSend(live, ed, opts);
  const tabs = <SendTabs signal={signal} mode={mode} />;
  if (mode === "replay") {
    return (
      <div class="stack">
        {tabs}
        <ReplayTab signal={signal} capture={capture} />
      </div>
    );
  }
  if (mode === "resend") {
    return (
      <div class="stack">
        {tabs}
        <ResendTab
          signal={signal}
          capture={capture}
          onLoaded={(l) => {
            setEd(editorOf(signal, l));
            setOpts(defaultOptions(true));
            location.hash = sendHref(signal, "compose");
          }}
        />
      </div>
    );
  }
  const options = (
    <SendOptionsCard opts={opts} setOpts={setOpts} dests={dests}>
      <ErrorBanner text={error} />
      {mode === "compose" && (
        <SendRow busy={busy} target={target} noTarget={noTarget} send={() => void send()} />
      )}
    </SendOptionsCard>
  );
  if (mode === "load") {
    return (
      <div class="stack">
        {tabs}
        <div class="hint">
          Load sends the request of the <a href={sendHref(signal, "compose")}>Compose</a> tab.
        </div>
        {options}
        <LoadCard body={() => sendBody(ed, opts)} target={target} noTarget={noTarget} live={live} />
      </div>
    );
  }
  return (
    <div class="stack">
      {tabs}
      <div class="split">
        <div class="stack">
          <EditorCard ed={ed} setEd={setEd} setError={setError} />
          <ComposerSteps
            steps={opts.steps}
            setSteps={(steps) => {
              setOpts({ ...opts, steps });
            }}
            signal={ed.signal}
            direct={opts.route === "direct"}
          />
          {options}
        </div>
        <Sends list={results} open={open} setOpen={setOpen} />
      </div>
    </div>
  );
}
