// One captured item: its fields, attributes, resource, trace and request.
import type { JSX } from "preact";
import { useCallback, useEffect, useState } from "preact/hooks";

import { Code } from "../components/code";
import { KV, Seg } from "../components/ui";
import { fromCapture, openInComposer } from "../lib/compose";
import { orDash, show } from "../lib/format";
import { itemFields } from "../lib/itemFields";
import type { Attrs, CaptureInfo, CapturedItem, ComposeLoad } from "../lib/types";
import { RequestDetail } from "./requests";
import { signalHref, traceHref } from "./trace";
import { TraceInline } from "./traceInline";

const KIND_TITLE = {
  traces: "Span",
  metrics: "Data point",
  logs: "Log record",
  profiles: "Profile",
};

interface Event {
  name: string;
  time: string;
  attributes?: Attrs;
}

interface Exemplar {
  time?: string;
  value?: number;
  trace_id?: string;
  span_id?: string;
  attributes?: Attrs;
}

// Exemplars lists a data point's exemplars, linked to their traces.
export function Exemplars({ list }: { list: unknown }): JSX.Element | null {
  const exs = Array.isArray(list) ? (list as Exemplar[]) : [];
  if (!exs.length) {
    return null;
  }
  return (
    <>
      <div class="section-title">Exemplars ({exs.length})</div>
      <table>
        <tbody>
          {exs.map((e, i) => (
            <tr key={i}>
              <td class="mono small">{orDash(e.time)}</td>
              <td class="num">{show(e.value)}</td>
              <td class="mono small">
                {e.trace_id ? (
                  <a href={traceHref(e.trace_id, e.span_id)} title="Open in the trace view">
                    {e.trace_id}
                  </a>
                ) : (
                  "no trace"
                )}
              </td>
              <td class="mono small hint">{orDash(e.span_id)}</td>
              <td class="small">
                <KV obj={e.attributes} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </>
  );
}

function Fields(props: {
  r: CapturedItem;
  onTrace: (t: string) => void;
  onTraceView: () => void;
}): JSX.Element {
  const { r } = props;
  const { attributes, events, links, exemplars, ...rest } = r.item;
  const evs = Array.isArray(events) ? (events as Event[]) : [];
  const lks = Array.isArray(links) ? links : [];
  return (
    <>
      <div class="section-title">{KIND_TITLE[r.signal]}</div>
      <div class="kv">
        {itemFields(rest).map((f) => [
          <span key={f.key}>{f.key}</span>,
          <span key={f.key + "="} class={f.bad ? "bad-text" : undefined}>
            {f.text}
          </span>,
        ])}
      </div>
      {r.trace_id && (
        <div class="inline" style={{ marginTop: "8px" }}>
          <button onClick={props.onTraceView}>Trace view</button>
          <button
            onClick={() => {
              props.onTrace(r.trace_id ?? "");
            }}
          >
            Filter list by trace
          </button>
          <a class="btn" href={signalHref(r.signal === "logs" ? "traces" : "logs", r.trace_id)}>
            {r.signal === "logs" ? "Spans of this trace" : "Logs of this trace"}
          </a>
        </div>
      )}
      <Exemplars list={exemplars} />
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

type View = "fields" | "json" | "trace";

const VIEWS: readonly (readonly [View, string])[] = [
  ["fields", "fields"],
  ["json", "JSON"],
];
const TRACE_VIEWS: readonly (readonly [View, string])[] = [...VIEWS, ["trace", "trace"]];

function str(v: unknown): string | undefined {
  return typeof v === "string" && v !== "" ? v : undefined;
}

export function ItemDetail(props: {
  r: CapturedItem;
  capture: CaptureInfo;
  onTrace: (t: string) => void;
}): JSX.Element {
  const { r, capture } = props;
  // The view stays when another item is selected, so you can go through
  // the items in the trace view.
  const [chosen, setView] = useState<View>("fields");
  const view = chosen === "trace" && !r.trace_id ? "fields" : chosen;
  const back = useCallback(() => {
    setView("fields");
  }, []);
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
        <Seg options={r.trace_id ? TRACE_VIEWS : VIEWS} value={view} onChange={setView} />
      </div>
      {view === "json" && (
        <div style={{ marginTop: "10px" }}>
          <Code lang="json" text={JSON.stringify(r, null, 2)} />
        </div>
      )}
      {view === "trace" && r.trace_id && (
        <TraceInline
          traceId={r.trace_id}
          spanId={r.signal === "traces" ? str(r.item.span_id) : undefined}
          onBack={back}
        />
      )}
      {view === "fields" && (
        <Fields
          r={r}
          onTrace={props.onTrace}
          onTraceView={() => {
            setView("trace");
          }}
        />
      )}
    </div>
  );
}
