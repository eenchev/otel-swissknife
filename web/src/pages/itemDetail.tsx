// One captured item: its fields, attributes, resource, trace and request.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { KV, Seg } from "../components/ui";
import { api } from "../lib/api";
import { fromCapture, openInComposer } from "../lib/compose";
import { orDash, show } from "../lib/format";
import type { Attrs, CaptureInfo, CapturedItem, ComposeLoad } from "../lib/types";
import { RequestDetail } from "./requests";

interface Span {
  r: CapturedItem;
  start: number;
  end: number;
}

function spans(items: CapturedItem[]): Span[] {
  return items
    .filter((r) => r.signal === "traces" && typeof r.item.start_time === "string")
    .map((r) => ({
      r,
      start: Date.parse(String(r.item.start_time)),
      end: Date.parse(String(r.item.end_time)),
    }))
    .sort((a, b) => a.start - b.start);
}

export function Waterfall({ items }: { items: CapturedItem[] }): JSX.Element {
  const list = spans(items);
  if (!list.length) {
    return (
      <div class="hint" style={{ marginTop: "8px" }}>
        {items.length} items of this trace are in the capture (no spans with timing).
      </div>
    );
  }
  const t0 = Math.min(...list.map((s) => s.start));
  const total = Math.max(Math.max(...list.map((s) => s.end)) - t0, 1);
  const pct = (v: number): string => String((v / total) * 100) + "%";
  return (
    <div style={{ marginTop: "10px" }}>
      <div class="hint">
        {list.length} spans of this trace in the capture · {total} ms
      </div>
      <div class="waterfall" style={{ marginTop: "6px" }}>
        {list.map((s) => (
          <div key={s.r.seq} class="wf-row" title={s.r.name}>
            <span class="wf-name">
              {s.r.service} · {s.r.name}
            </span>
            <div class="wf-track">
              <div
                class={s.r.error ? "wf-bar err" : "wf-bar"}
                style={{ left: pct(s.start - t0), width: pct(s.end - s.start) }}
              />
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

const KIND_TITLE = { traces: "Span", metrics: "Data point", logs: "Log record" };

function filled(v: unknown): boolean {
  return v !== "" && v !== null && v !== undefined && !(Array.isArray(v) && v.length === 0);
}

interface Event {
  name: string;
  time: string;
  attributes?: Attrs;
}

function Fields(props: {
  r: CapturedItem;
  capture: CaptureInfo;
  onTrace: (t: string) => void;
}): JSX.Element {
  const { r, capture } = props;
  const [trace, setTrace] = useState<{ items: CapturedItem[] } | null>(null);
  const { attributes, events, links, ...rest } = r.item;
  const evs = Array.isArray(events) ? (events as Event[]) : [];
  const lks = Array.isArray(links) ? links : [];
  const loadTrace = async (): Promise<void> => {
    setTrace(await api(`/captures/${capture.id}/traces/${r.trace_id ?? ""}`));
  };
  return (
    <>
      <div class="section-title">{KIND_TITLE[r.signal]}</div>
      <div class="kv">
        {Object.entries(rest)
          .filter(([, v]) => filled(v))
          .map(([k, v]) => [<span key={k}>{k}</span>, <span key={k + "="}>{show(v)}</span>])}
      </div>
      {r.trace_id && (
        <div class="inline" style={{ marginTop: "8px" }}>
          <button onClick={() => void loadTrace()}>Show this trace's items in capture</button>
          <button
            class="ghost"
            onClick={() => {
              props.onTrace(r.trace_id ?? "");
            }}
          >
            Filter list by trace
          </button>
        </div>
      )}
      {trace && <Waterfall items={trace.items} />}
      <div class="section-title">Attributes</div>
      <KV obj={attributes as Attrs | undefined} />
      {evs.length > 0 && <div class="section-title">Events ({evs.length})</div>}
      {evs.map((e, i) => (
        <div key={i} class="small">
          <b>{e.name}</b> <span class="hint">{e.time}</span>
          <KV obj={e.attributes} />
        </div>
      ))}
      {lks.length > 0 && <div class="section-title">Links ({lks.length})</div>}
      {lks.length > 0 && <pre class="json">{JSON.stringify(lks, null, 2)}</pre>}
      <div class="section-title">Resource</div>
      <KV obj={r.resource} />
      <div class="section-title">Scope</div>
      <div class="kv">
        <span>name</span>
        <span>{orDash(r.scope.name)}</span>
        <span>version</span>
        <span>{orDash(r.scope.version)}</span>
      </div>
      <KV obj={r.scope.attributes} />
      {r.request && <div class="section-title">Request & backend answers</div>}
      {r.request && <RequestDetail r={r.request} />}
    </>
  );
}

// useSnapshots fetches the item's OTLP (and its trace's) right away: a busy
// live tail can evict them before the user clicks "Edit & resend".
function useSnapshots(r: CapturedItem, capture: string): [ComposeLoad | null, ComposeLoad | null] {
  const [snap, setSnap] = useState<ComposeLoad | null>(null);
  const [traceSnap, setTraceSnap] = useState<ComposeLoad | null>(null);
  useEffect(() => {
    setSnap(null);
    setTraceSnap(null);
    fromCapture({ capture, seqs: [r.seq] }).then(setSnap, () => undefined);
    if (r.trace_id) {
      fromCapture({ capture, trace_id: r.trace_id }).then(setTraceSnap, () => undefined);
    }
  }, [r.seq, r.trace_id, capture]);
  return [snap, traceSnap];
}

const VIEWS = [
  ["fields", "fields"],
  ["json", "JSON"],
] as const;

export function ItemDetail(props: {
  r: CapturedItem;
  capture: CaptureInfo;
  onTrace: (t: string) => void;
}): JSX.Element {
  const { r, capture } = props;
  const [view, setView] = useState<"fields" | "json">("fields");
  const [snap, traceSnap] = useSnapshots(r, capture.id);
  const traceLabel = traceSnap?.items ? ` (${String(traceSnap.items)})` : "";
  return (
    <div>
      <div class="inline" style={{ marginBottom: "10px" }}>
        <button
          class="primary"
          onClick={() => void openInComposer(snap ?? { capture: capture.id, seqs: [r.seq] })}
        >
          Edit & resend
        </button>
        {r.trace_id && (
          <button
            onClick={() =>
              void openInComposer(traceSnap ?? { capture: capture.id, trace_id: r.trace_id })
            }
          >
            Edit & resend whole trace{traceLabel}
          </button>
        )}
      </div>
      <div class="spread">
        <h3 style={{ wordBreak: "break-all" }}>{r.name || "(no name)"}</h3>
        <Seg options={VIEWS} value={view} onChange={setView} />
      </div>
      {view === "json" ? (
        <pre class="json" style={{ marginTop: "10px" }}>
          {JSON.stringify(r, null, 2)}
        </pre>
      ) : (
        <Fields r={r} capture={capture} onTrace={props.onTrace} />
      )}
    </div>
  );
}
