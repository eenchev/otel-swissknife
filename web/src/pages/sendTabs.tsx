// The tabs of the Send page: one home for all outbound traffic.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { CapturePicker } from "../components/capturePicker";
import { PageTabs } from "../components/pageTabs";
import { api } from "../lib/api";
import { usePoll } from "../lib/hooks";
import type { CaptureInfo, Signal } from "../lib/types";
import { ReplayPanel } from "./replay";
import { SEND_MODES, type SendMode, sendHref } from "../lib/sendMode";

export function SendTabs({ signal, mode }: { signal: Signal; mode: SendMode }): JSX.Element {
  return (
    <PageTabs
      label="Send a sample"
      title="Send a sample"
      value={mode}
      tabs={SEND_MODES.map(([k, l]) => [k, l, sendHref(signal, k)] as const)}
    />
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
      <CapturePicker captures={props.list} value={props.cur?.id ?? ""} onChange={props.onPick} />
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
