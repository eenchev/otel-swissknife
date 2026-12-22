// One captured item: its fields, attributes, resource, trace and request.
import type { ComponentChildren, JSX } from "preact";
import { useCallback, useEffect, useState } from "preact/hooks";

import { Code } from "../components/code";
import { type MenuAction, More } from "../components/popover";
import { CopyButton, KV, Seg } from "../components/ui";
import { api } from "../lib/api";
import { fromCapture, openInComposer } from "../lib/compose";
import { orDash, show } from "../lib/format";
import { itemFields } from "../lib/itemFields";
import type { Attrs, CaptureInfo, CapturedItem, ComposeLoad } from "../lib/types";
import { RequestDetail } from "./requests";
import { signalHref, traceHref } from "./trace";
import { ItemFlame } from "./profileFlame";
import { TraceInline, TraceLogs } from "./traceInline";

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

// Section is a part of the detail that the user can close, as in the span
// detail of the Grafana trace explorer. It shows how many rows it has.
function Section(props: {
  title: string;
  count?: number;
  children: ComponentChildren;
}): JSX.Element {
  return (
    <details class="sec" open>
      <summary>
        {props.title}
        {props.count !== undefined && <span class="count">{props.count}</span>}
      </summary>
      {props.children}
    </details>
  );
}

// SUMMARY are the fields in the chips at the top of the detail.
const SUMMARY: Record<string, string[]> = {
  traces: ["kind", "duration", "status"],
  metrics: ["type", "unit", "value"],
  logs: ["severity_text", "event_name"],
  profiles: [],
};

/** summaryOf is the chips of an item: its service, then the main fields. */
export function summaryOf(r: CapturedItem, fields: ReturnType<typeof itemFields>): Field[] {
  const pick = SUMMARY[r.signal] ?? [];
  const main = fields.filter((f) => pick.includes(f.key));
  return [{ key: "service", text: r.service ?? "unknown" }, ...main];
}
type Field = ReturnType<typeof itemFields>[number];

function Chips({ list }: { list: Field[] }): JSX.Element {
  return (
    <div class="detail-chips">
      {list.map((f) => (
        <span key={f.key} class={f.bad ? "chip bad" : "chip"}>
          <span class="muted">{f.key.replace(/_/g, " ")}</span> {f.text}
        </span>
      ))}
    </div>
  );
}

function count(obj: unknown): number {
  return typeof obj === "object" && obj !== null ? Object.keys(obj).length : 0;
}

// FieldValue links the trace id and span id of an item to the trace view.
export function FieldValue({ r, f }: { r: CapturedItem; f: Field }): JSX.Element {
  const id = r.trace_id;
  if (!id || (f.key !== "trace_id" && f.key !== "span_id")) {
    return <>{f.text}</>;
  }
  return (
    <a
      class="mono"
      href={traceHref(id, f.key === "span_id" ? f.text : undefined)}
      title="Open in the trace view"
    >
      {f.text}
    </a>
  );
}

function Fields(props: { r: CapturedItem }): JSX.Element {
  const { r } = props;
  const { attributes, events, links, exemplars, ...rest } = r.item;
  const evs = Array.isArray(events) ? (events as Event[]) : [];
  const lks = Array.isArray(links) ? links : [];
  const fields = itemFields(rest);
  return (
    <>
      <Chips list={summaryOf(r, fields)} />
      <Section title={KIND_TITLE[r.signal]} count={fields.length}>
        <div class="kv">
          {fields.map((f) => [
            <span key={f.key}>{f.key}</span>,
            <span key={f.key + "="} class={f.bad ? "bad-text" : undefined}>
              <FieldValue r={r} f={f} />
            </span>,
          ])}
        </div>
      </Section>
      <Exemplars list={exemplars} />
      <Section title={KIND_TITLE[r.signal] + " attributes"} count={count(attributes)}>
        <KV obj={attributes as Attrs | undefined} />
      </Section>
      {evs.length > 0 && (
        <Section title="Events" count={evs.length}>
          {evs.map((e, i) => (
            <div key={i} class="small event">
              <b>{e.name}</b> <span class="hint">{e.time}</span>
              <KV obj={e.attributes} />
            </div>
          ))}
        </Section>
      )}
      {lks.length > 0 && (
        <Section title="Links" count={lks.length}>
          <pre class="json">{JSON.stringify(lks, null, 2)}</pre>
        </Section>
      )}
      <Section title="Resource attributes" count={count(r.resource)}>
        <KV obj={r.resource} />
      </Section>
      <Section title="Scope">
        <div class="kv">
          <span>name</span>
          <span>{orDash(r.scope.name)}</span>
          <span>version</span>
          <span>{orDash(r.scope.version)}</span>
        </div>
        {count(r.scope.attributes) > 0 && <KV obj={r.scope.attributes} />}
      </Section>
      {r.request && (
        <Section title="Request & backend answers">
          <RequestDetail r={r.request} />
        </Section>
      )}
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
    // stale: another item is open now, so a late answer must not replace its data.
    let stale = false;
    const keep =
      (set: (l: ComposeLoad) => void) =>
      (l: ComposeLoad): void => {
        if (!stale) {
          set(l);
        }
      };
    fromCapture({ capture, seqs: [r.seq] }).then(keep(setSnap), () => undefined);
    if (r.trace_id) {
      fromCapture({ capture, trace_id: r.trace_id }).then(keep(setTraceSnap), () => undefined);
    }
    return () => {
      stale = true;
    };
  }, [r.seq, r.trace_id, capture]);
  return [snap, traceSnap];
}

type View = "fields" | "json" | "flame" | "trace" | "logs";

const VIEWS: readonly (readonly [View, string])[] = [
  ["fields", "Fields"],
  ["json", "JSON"],
];

// TraceCounts are the captured spans and logs of a trace, so the detail can
// show before a click if the other signal has items.
export interface TraceCounts {
  spans: number;
  logs: number;
}

function useTraceCounts(traceId: string | undefined): TraceCounts | null {
  const [counts, setCounts] = useState<TraceCounts | null>(null);
  useEffect(() => {
    setCounts(null);
    if (!traceId) {
      return undefined;
    }
    let stale = false;
    api<{ items?: CapturedItem[] }>("/traces/" + encodeURIComponent(traceId)).then(
      (d) => {
        if (stale) {
          return;
        }
        const items = d.items ?? [];
        setCounts({
          spans: items.filter((i) => i.signal === "traces").length,
          logs: items.filter((i) => i.signal === "logs").length,
        });
      },
      () => undefined,
    );
    return () => {
      stale = true;
    };
  }, [traceId]);
  return counts;
}

// paren is " (n)" when the count is known, else "".
function paren(n: number | undefined): string {
  return n === undefined ? "" : ` (${String(n)})`;
}

// viewsOf are the views of an item: a profile has a flame graph, an item
// with a trace has its trace and logs.
function viewsOf(
  r: CapturedItem,
  counts: TraceCounts | null,
): readonly (readonly [View, string])[] {
  const out: (readonly [View, string])[] = [...VIEWS];
  if (r.signal === "profiles") {
    out.push(["flame", "Flame graph"]);
  }
  if (r.trace_id) {
    out.push(["trace", "Trace" + paren(counts?.spans)], ["logs", "Logs" + paren(counts?.logs)]);
  }
  return out;
}

// viewFor is the chosen view when the item has it, else the fields.
function viewFor(chosen: View, r: CapturedItem): View {
  if ((chosen === "trace" || chosen === "logs") && !r.trace_id) {
    return "fields";
  }
  return chosen === "flame" && r.signal !== "profiles" ? "fields" : chosen;
}

function str(v: unknown): string | undefined {
  return typeof v === "string" && v !== "" ? v : undefined;
}

// traceActions are the "⋯" actions of an item with a trace.
// The URL of the page is a link to the open item (see useShareable).
const COPY_LINK: MenuAction = {
  label: "Copy link to this item",
  onClick: () => void navigator.clipboard.writeText(location.href),
};

function traceActions(
  r: CapturedItem,
  capture: CaptureInfo,
  known: { traceSnap: ComposeLoad | null; counts: TraceCounts | null },
  onTrace: (t: string) => void,
): MenuAction[] {
  const { traceSnap, counts } = known;
  const id = r.trace_id;
  if (!id) {
    return [];
  }
  const n = traceSnap?.items ? ` (${String(traceSnap.items)})` : "";
  const actions: MenuAction[] = [
    {
      label: "Edit & resend whole trace" + n,
      onClick: () => void openInComposer(traceSnap ?? { capture: capture.id, trace_id: id }),
    },
    {
      label: "Filter list by trace",
      onClick: () => {
        onTrace(id);
      },
    },
  ];
  // The logs of the trace have their own tab. A log links to the spans.
  if (r.signal === "logs") {
    actions.push({
      label: "Spans of this trace" + paren(counts?.spans),
      href: signalHref("traces", id),
    });
  }
  return actions;
}

// A log message and a span name get a row of their own above the views and
// the actions, as they are often long.
const ownRow = (r: CapturedItem): boolean => r.signal === "logs" || r.signal === "traces";

/**
 * ItemTitle is the name of an item on one line, cut with "…". The full
 * text shows on hover, and a click (a tap on a phone) shows it all. A log
 * message has a Copy button at the right.
 */
export function ItemTitle(props: { name: string; copy: boolean }): JSX.Element {
  const [full, setFull] = useState(false);
  useEffect(() => {
    setFull(false);
  }, [props.name]);
  return (
    <div class="item-title">
      <h2
        class={full ? "full" : "cut"}
        title={props.name}
        onClick={() => {
          setFull(!full);
        }}
      >
        {props.name}
      </h2>
      {props.copy && <CopyButton text={props.name} />}
    </div>
  );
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
  const view = viewFor(chosen, r);
  // focus is the span to open in the trace view, from a click in the logs.
  const [focus, setFocus] = useState<string | undefined>(undefined);
  useEffect(() => {
    setFocus(undefined);
  }, [r.seq]);
  const back = useCallback(() => {
    setView("fields");
  }, []);
  const [snap, traceSnap] = useSnapshots(r, capture.id);
  const counts = useTraceCounts(r.trace_id);
  return (
    <div>
      <div class={ownRow(r) ? "item-head own-row" : "spread"}>
        {ownRow(r) ? (
          <ItemTitle name={r.name || "(no name)"} copy={r.signal === "logs"} />
        ) : (
          <h2 class="break-all">{r.name || "(no name)"}</h2>
        )}
        <div class="inline">
          <Seg options={viewsOf(r, counts)} value={view} onChange={setView} />
          {/* The main action and its ⋯ menu stay on one line on a phone. */}
          <span class="inline no-wrap">
            <button
              class="primary"
              onClick={() => void openInComposer(snap ?? { capture: capture.id, seqs: [r.seq] })}
            >
              Edit & resend
            </button>
            <More
              actions={[
                COPY_LINK,
                ...traceActions(r, capture, { traceSnap, counts }, props.onTrace),
              ]}
            />
          </span>
        </div>
      </div>
      {view === "json" && (
        <div class="mt-3">
          <Code lang="json" text={JSON.stringify(r, null, 2)} />
        </div>
      )}
      {view === "flame" && <ItemFlame capture={capture.id} seq={r.seq} />}
      {view === "trace" && r.trace_id && (
        <TraceInline
          traceId={r.trace_id}
          spanId={focus ?? (r.signal === "traces" ? str(r.item.span_id) : undefined)}
          onBack={back}
        />
      )}
      {view === "logs" && r.trace_id && (
        <TraceLogs
          traceId={r.trace_id}
          onSpan={(id) => {
            setFocus(id);
            setView("trace");
          }}
        />
      )}
      {view === "fields" && <Fields r={r} />}
    </div>
  );
}
