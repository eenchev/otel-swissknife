// Compose a custom OTLP request, or edit captured data, and send it.
import { prettyJSON } from "../lib/json";
import { askConfirm, askText } from "../components/dialog";
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { LintEditor } from "../components/lintEditor";
import { captureLabel, useCaptureList } from "../components/capturePicker";
import { ErrorBanner, Seg } from "../components/ui";
import { api, message } from "../lib/api";
import { fromCapture, takeComposerLoad } from "../lib/compose";
import { otlpCheck } from "../lib/otlpCheck";
import { usePoll } from "../lib/hooks";
import type { Instance, InstancePage } from "../lib/clusterTypes";
import { onMain } from "../lib/features";
import type { CaptureInfo, ComposeLoad, DestStatus, SendResult, Signal } from "../lib/types";
import type { SendOptions } from "./sendOptions";
import { SendOptionsCard, defaultOptions, sendBody, targetText } from "./sendOptions";
import { ComposerSteps } from "./composerSteps";
import { LoadCard } from "./load";
import { Sends } from "./sends";
import type { SendHow, SendMode } from "../lib/sendMode";
import { ReplayTab, SendTabs } from "./sendTabs";
import { Select } from "../components/select";

type Drafts = Record<string, { signal: Signal; otlp: string }>;

// useDests are the destinations to send to. On Main they are the ones of
// the running ingestors: Main writes a command, an ingestor sends.
function useDests(live: boolean): DestStatus[] {
  const [d] = usePoll(
    () =>
      onMain()
        ? api<InstancePage>("/cluster/instances?role=ingestor&current=true&limit=500").then(
            (p) => ({ destinations: ingestorDests(p.instances ?? []) }),
          )
        : api<{ destinations: DestStatus[] }>("/destinations"),
    [],
    5000,
    live,
  );
  return d?.destinations ?? [];
}

/** ingestorDests are the destination names of the running ingestors, once each. */
export function ingestorDests(list: Instance[]): DestStatus[] {
  const names = new Set<string>();
  for (const i of list) {
    if (i.health === "up") {
      for (const x of i.details?.ingestor?.destinations ?? []) {
        names.add(x.name);
      }
    }
  }
  return [...names].sort().map((name) => ({ config: { name } }) as unknown as DestStatus);
}

function loadDrafts(): Drafts {
  try {
    return JSON.parse(localStorage.getItem("osk-drafts") ?? "{}") as Drafts;
  } catch {
    return {}; // a damaged store must not stop the page
  }
}

interface Editor {
  signal: Signal;
  kind: string;
  text: string;
  origin: "composer" | "resend";
}

// StartPicker is where the request of the editor comes from: a
// template, the newest items of a capture, or a saved draft.
function StartPicker(props: {
  ed: Editor;
  kinds: string[];
  drafts: Drafts;
  captures: CaptureInfo[];
  onTemplate: (kind: string) => void;
  onCapture: (id: string) => void;
  onDraft: (d: { signal: Signal; otlp: string }) => void;
}): JSX.Element {
  const { ed } = props;
  const names = Object.keys(props.drafts).filter((n) => props.drafts[n]?.signal === ed.signal);
  const value = ed.origin === "resend" ? "" : "t:" + (ed.kind || (props.kinds[0] ?? ""));
  const options = [
    ...(ed.origin === "resend" ? [{ value: "", label: "captured data" }] : []),
    ...props.kinds.map((k) => ({ value: "t:" + k, label: "template: " + k })),
    ...props.captures.map((c) => ({
      value: "c:" + c.id,
      label: "capture: " + captureLabel(c),
      disabled: !c.buffered,
    })),
    ...names.map((n) => ({ value: "d:" + n, label: "draft: " + n })),
  ];
  return (
    <Select
      aria-label="Start from"
      title="Start from a template, the newest 1000 items of a capture, or a saved draft"
      value={value}
      options={options}
      onChange={(v) => {
        const rest = v.slice(2);
        if (v.startsWith("t:")) {
          props.onTemplate(rest);
        } else if (v.startsWith("c:")) {
          props.onCapture(rest);
        } else {
          const d = props.drafts[rest];
          if (d) {
            props.onDraft(d);
          }
        }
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

function EditorFooter(): JSX.Element {
  return (
    <div class="hint mt-2">
      OTLP/JSON (hex trace/span ids). Placeholders:{" "}
      {"{{now}}, {{now-5s}}, {{trace_id}}, {{span_id}}, {{span_id:name}}, {{seq}}"}.
    </div>
  );
}

function EditorCard(props: {
  ed: Editor;
  setEd: (e: Editor) => void;
  setError: (e: string | null) => void;
  onCapture: (id: string) => void;
}): JSX.Element {
  const { ed, setEd, setError } = props;
  const [kinds, template] = useTemplates();
  const [captures] = useCaptureList(ed.signal, false);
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
  const saveDraft = async (): Promise<void> => {
    const name = await askText({ title: "Save draft", label: "Draft name", ok: "Save" });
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
        <StartPicker
          ed={ed}
          kinds={kinds?.[ed.signal] ?? []}
          drafts={drafts}
          captures={captures}
          onTemplate={(k) => {
            load(ed.signal, k);
          }}
          onCapture={props.onCapture}
          onDraft={(d) => {
            setEd({ ...ed, signal: d.signal, text: prettyJSON(d.otlp), origin: "composer" });
          }}
        />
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
        actions={
          <button
            class="ghost"
            onClick={() => {
              void saveDraft();
            }}
          >
            Save draft
          </button>
        }
      />
      <CheckLine signal={ed.signal} text={ed.text} />
      <EditorFooter />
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
    <div class="inline mt-3">
      <button
        class="primary"
        disabled={props.busy || props.noTarget}
        aria-busy={props.busy}
        onClick={props.send}
      >
        Send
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
    if (
      !(await askConfirm({
        title: "Send the request?",
        text: `Send this ${ed.signal} request ${times}to ${targetText(opts)}.`,
        ok: "Send",
      }))
    ) {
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

const HOWS = [
  ["once", "Once"],
  ["load", "Load"],
] as const;

// useCaptureLoad loads the newest items of a capture into the editor.
function useCaptureLoad(
  signal: Signal,
  setEd: (e: Editor) => void,
  setOpts: (o: SendOptions) => void,
  setError: (e: string | null) => void,
): (id: string) => void {
  return (id) => {
    setError(null);
    fromCapture({ capture: id, all: true }).then(
      (l) => {
        setEd(editorOf(signal, l));
        setOpts(defaultOptions(true));
      },
      (e: unknown) => {
        setError(message(e));
      },
    );
  };
}

// Composer is the Send page. It sends one signal: the signal of the
// sidebar. Compose sends its request once (or a few times) or as a load
// run; Replay sends a capture again at its own timing.
export function Composer({
  live,
  signal,
  mode = "compose",
  capture = null,
}: ComposerProps): JSX.Element {
  const [loaded] = useState(takeComposerLoad);
  const [ed, setEd] = useState<Editor>(() => editorOf(signal, loaded));
  const [opts, setOpts] = useState<SendOptions>(() => defaultOptions(!!loaded));
  const [how, setHow] = useState<SendHow>("once");
  const dests = useDests(live);
  const target = targetText(opts);
  const noTarget = opts.route === "direct" && !opts.dest;
  const { busy, error, setError, open, setOpen, results, send } = useSend(live, ed, opts);
  const fromCap = useCaptureLoad(signal, setEd, setOpts, setError);
  const tabs = <SendTabs signal={signal} mode={mode} />;
  if (mode === "replay") {
    return (
      <div class="stack">
        {tabs}
        <ReplayTab signal={signal} capture={capture} />
      </div>
    );
  }
  return (
    <div class="stack">
      {tabs}
      <div class="split">
        <div class="stack">
          <EditorCard ed={ed} setEd={setEd} setError={setError} onCapture={fromCap} />
          <ComposerSteps
            steps={opts.steps}
            setSteps={(steps) => {
              setOpts({ ...opts, steps });
            }}
            signal={ed.signal}
            direct={opts.route === "direct"}
          />
          <SendOptionsCard
            opts={opts}
            setOpts={setOpts}
            dests={dests}
            repeat={how === "once"}
            head={<Seg options={HOWS} value={how} onChange={setHow} label="How to send" />}
          >
            <ErrorBanner text={error} />
            {how === "once" && (
              <SendRow busy={busy} target={target} noTarget={noTarget} send={() => void send()} />
            )}
          </SendOptionsCard>
          {how === "load" && (
            <LoadCard
              body={() => sendBody(ed, opts)}
              target={target}
              noTarget={noTarget}
              live={live}
            />
          )}
        </div>
        <Sends list={results} open={open} setOpen={setOpen} />
      </div>
    </div>
  );
}
