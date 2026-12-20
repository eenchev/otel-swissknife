// The tabs of the Send page: one home for all outbound traffic.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Select } from "../components/select";
import { ErrorBanner, useActiveInView } from "../components/ui";
import { api, message } from "../lib/api";
import { fromCapture } from "../lib/compose";
import { usePoll } from "../lib/hooks";
import type { CaptureInfo, ComposeLoad, Signal } from "../lib/types";
import { ReplayPanel } from "./replay";
import { SEND_MODES, type SendMode, sendHref } from "../lib/sendMode";

export function SendTabs({ signal, mode }: { signal: Signal; mode: SendMode }): JSX.Element {
  return (
    <nav class="page-tabs" aria-label="Send" ref={useActiveInView(mode)}>
      {SEND_MODES.map(([k, l]) => (
        <a
          key={k}
          href={sendHref(signal, k)}
          class={k === mode ? "on" : ""}
          aria-current={k === mode ? "page" : undefined}
        >
          {l}
        </a>
      ))}
    </nav>
  );
}

// useCaptures lists the captures of one signal and keeps one picked.
function useCaptures(
  signal: Signal,
  first: string | null,
): [CaptureInfo[], CaptureInfo | undefined, (id: string) => void] {
  const [d] = usePoll(
    () => api<{ captures: CaptureInfo[] }>(`/captures?signal=${signal}`),
    [],
    5000,
  );
  const list = d?.captures ?? [];
  const [id, setId] = useState(first ?? "");
  return [list, list.find((c) => c.id === id) ?? list[0], setId];
}

function CapturePick(props: {
  list: CaptureInfo[];
  cur: CaptureInfo | undefined;
  onPick: (id: string) => void;
}): JSX.Element {
  return (
    <label class="field">
      Capture
      <Select
        value={props.cur?.id ?? ""}
        options={props.list.map((c) => ({
          value: c.id,
          label: `${c.name} (${String(c.buffered)} items)`,
        }))}
        onChange={props.onPick}
      />
    </label>
  );
}

function NoCaptures({ signal }: { signal: Signal }): JSX.Element {
  return (
    <div class="card empty">
      No {signal} captures yet. <a href={`#/${signal}`}>Open the Items view</a> to make one.
    </div>
  );
}

// ResendTab loads the items of a capture into the editor of the Compose tab.
export function ResendTab(props: {
  signal: Signal;
  capture: string | null;
  onLoaded: (l: ComposeLoad) => void;
}): JSX.Element {
  const [list, cur, pick] = useCaptures(props.signal, props.capture);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  if (!list.length) {
    return <NoCaptures signal={props.signal} />;
  }
  const load = async (): Promise<void> => {
    if (!cur) {
      return;
    }
    setBusy(true);
    setErr(null);
    try {
      props.onLoaded(await fromCapture({ capture: cur.id, all: true }));
    } catch (e) {
      setErr(message(e));
    }
    setBusy(false);
  };
  return (
    <div class="card stack">
      <h2>Resend captured items</h2>
      <div class="hint">
        Loads the newest 1000 items of a capture as one request. Edit it, then send it. To resend
        some items only, select them on the <a href={`#/${props.signal}`}>Items</a> view.
      </div>
      <div class="form-grid">
        <CapturePick list={list} cur={cur} onPick={pick} />
      </div>
      <ErrorBanner text={err} />
      <div class="inline">
        <button class="primary" disabled={busy || !cur?.buffered} onClick={() => void load()}>
          {busy ? "Loading…" : "Edit and resend"}
        </button>
      </div>
    </div>
  );
}

// ReplayTab sends the items of a capture again at their original timing.
export function ReplayTab({
  signal,
  capture,
}: {
  signal: Signal;
  capture: string | null;
}): JSX.Element {
  const [list, cur, pick] = useCaptures(signal, capture);
  if (!list.length || !cur) {
    return <NoCaptures signal={signal} />;
  }
  return (
    <ReplayPanel key={cur.id} capture={cur}>
      <CapturePick list={list} cur={cur} onPick={pick} />
    </ReplayPanel>
  );
}
