// Trace view: a trace's spans as a waterfall, with its logs and the metric
// data points whose exemplars point to it, from every capture.
import type { JSX } from "preact";
import { useRef, useState } from "preact/hooks";

import { ErrorBanner, KV, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { fmtMs, fmtTime, show } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import { rowKey } from "../lib/keys";
import { buildTrace, mergeItems, serviceGraph, type SpanRow, type Trace } from "../lib/trace";
import type { Attrs, CapturedItem } from "../lib/types";
import { DestAnswers } from "./requests";
import { ServiceMap } from "./serviceMap";

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

// traceHref opens the trace view, with one span selected when given.
export function traceHref(id: string, span?: string): string {
  return "#/trace?id=" + encodeURIComponent(id) + (span ? "&span=" + encodeURIComponent(span) : "");
}

// signalHref opens a signal's live tail filtered to one trace.
export function signalHref(signal: string, id: string): string {
  return "#/" + signal + "?tab=captures&trace=" + encodeURIComponent(id);
}

// sevState is the pill color of a log record: red for errors, yellow for
// warnings, grey for the others.
export function sevState(l: CapturedItem): string {
  if (l.error) {
    return "error";
  }
  return /^warn/i.test(l.type) ? "warn" : "disabled";
}

// clamp keeps a time in the trace; a log record after the last span stays
// at the end of the track.
const clamp = (v: number, total: number): number => Math.min(Math.max(v, 0), total);

export function Row(props: {
  s: SpanRow;
  total: number;
  open: boolean;
  onOpen: () => void;
}): JSX.Element {
  const { s, total } = props;
  const pct = (v: number): string => String((v / total) * 100) + "%";
  return (
    <div
      class={props.open ? "wf-row selected" : "wf-row"}
      title={s.r.name}
      tabIndex={0}
      role="button"
      aria-pressed={props.open}
      onClick={props.onOpen}
      onKeyDown={(e) => {
        rowKey(e, props.onOpen);
      }}
    >
      <span class="wf-name" style={{ paddingLeft: String(s.depth * 14) + "px" }}>
        <span class="hint">{s.r.service}</span> {s.r.name}
      </span>
      <div class="wf-track">
        <div
          class={s.r.error ? "wf-bar err" : "wf-bar"}
          style={{ left: pct(s.start), width: pct(s.dur) }}
        />
        {s.logs.map((t, i) => (
          <div key={i} class="wf-log" style={{ left: pct(clamp(t, total)) }} title="log record" />
        ))}
      </div>
      <span class="wf-dur">{fmtMs(s.dur)}</span>
    </div>
  );
}

function SpanLogs({ logs }: { logs: CapturedItem[] }): JSX.Element | null {
  if (!logs.length) {
    return null;
  }
  return (
    <>
      <div class="section-title">Logs of this span ({logs.length})</div>
      {logs.map((l) => (
        <div key={l.seq} class="small">
          <span class="mono hint">{fmtTime(str(l.item.time) || l.captured)}</span>{" "}
          <Pill state={sevState(l)}>{l.type}</Pill> {l.name}
        </div>
      ))}
    </>
  );
}

export function SpanDetail({ r, logs }: { r: CapturedItem; logs: CapturedItem[] }): JSX.Element {
  const st = r.item.status as { code?: string; message?: string } | undefined;
  return (
    <div class="card">
      <div class="head">
        <h2>
          {r.service} · {r.name}
        </h2>
        {st?.code && <Pill state={st.code === "ERROR" ? "error" : "ok"}>{st.code}</Pill>}
      </div>
      <div class="kv">
        {["kind", "span_id", "parent_span_id", "start_time", "duration_ms"].map((k) => [
          <span key={k}>{k}</span>,
          <span key={k + "="}>{show(r.item[k])}</span>,
        ])}
      </div>
      {st?.message && <div class="small">{st.message}</div>}
      <SpanLogs logs={logs} />
      {r.request && (
        <>
          <div class="section-title">Backend answers (request #{r.request.id})</div>
          <DestAnswers r={r.request} />
        </>
      )}
      <div class="section-title">Attributes</div>
      <KV obj={r.item.attributes as Attrs | undefined} />
      <div class="section-title">Resource</div>
      <KV obj={r.resource} />
    </div>
  );
}

export function Logs(props: { t: Trace; select: (id: string) => void }): JSX.Element {
  const name = (id: unknown): string => props.t.rows.find((s) => s.id === id)?.r.name ?? str(id);
  return (
    <div class="card flush">
      <div class="head">
        <h2>Logs of this trace ({props.t.logs.length})</h2>
      </div>
      <table>
        <tbody>
          {props.t.logs.map((l) => (
            <tr
              key={l.seq}
              class="clickable"
              onClick={() => {
                props.select(str(l.item.span_id));
              }}
            >
              <td class="mono small">{fmtTime(str(l.item.time) || l.captured)}</td>
              <td>
                <Pill state={sevState(l)}>{l.type}</Pill>
              </td>
              <td class="small">{l.service}</td>
              <td class="trunc">{l.name}</td>
              <td class="small hint trunc">{name(l.item.span_id)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// exemplarSpans are the span ids of m's exemplars that are in this trace.
function exemplarSpans(m: CapturedItem, t: Trace): string[] {
  const exs = Array.isArray(m.item.exemplars) ? (m.item.exemplars as Attrs[]) : [];
  const ids = new Set(t.rows.map((r) => r.id));
  return [...new Set(exs.map((e) => str(e.span_id)).filter((s) => ids.has(s)))];
}

function Metrics({ t, select }: { t: Trace; select: (id: string) => void }): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>Metric data points with exemplars in this trace ({t.metrics.length})</h2>
      </div>
      <table>
        <tbody>
          {t.metrics.map((m) => (
            <tr key={m.seq}>
              <td class="mono small">{fmtTime(str(m.item.time) || m.captured)}</td>
              <td class="mono trunc">{m.name}</td>
              <td class="small">{m.service}</td>
              <td class="small">{m.type}</td>
              <td class="num">{show(m.item.value ?? m.item.sum)}</td>
              <td class="small">
                {exemplarSpans(m, t).map((s) => (
                  <a
                    key={s}
                    href={"#"}
                    onClick={(e) => {
                      e.preventDefault();
                      select(s);
                    }}
                  >
                    exemplar span {s.slice(0, 8)}
                  </a>
                ))}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function TraceBody({ t, span }: { t: Trace; span: string | null }): JSX.Element {
  const [open, setOpen] = useState<string | null>(span);
  const sel = t.rows.find((s) => s.id === open);
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h2>
            {t.rows.length === 0
              ? "No spans"
              : `${String(t.rows.length)} ${t.rows.length === 1 ? "span" : "spans"} · ${fmtMs(t.total)}`}
            {t.services.length > 0 && " · " + t.services.join(", ")}
          </h2>
          {t.errors > 0 && <Pill state="error">{String(t.errors)} errors</Pill>}
        </div>
        {t.rows.length === 0 ? (
          <div class="empty">
            No spans of this trace are captured. The live tail keeps only the newest items. To keep
            all of a trace, add a capture filter on its <code>trace_id</code>.
          </div>
        ) : (
          <div class="waterfall">
            {t.rows.map((s) => (
              <Row
                key={s.id}
                s={s}
                total={t.total}
                open={s.id === open}
                onOpen={() => {
                  setOpen(s.id === open ? null : s.id);
                }}
              />
            ))}
          </div>
        )}
      </div>
      {sel && <SpanDetail r={sel.r} logs={t.logs.filter((l) => str(l.item.span_id) === sel.id)} />}
      {t.rows.length > 0 && (
        <div class="card">
          <div class="head">
            <h2>Service map</h2>
          </div>
          <ServiceMap g={serviceGraph(t.rows)} selected={sel?.r.service} />
        </div>
      )}
      {t.logs.length > 0 && <Logs t={t} select={setOpen} />}
      {t.metrics.length > 0 && <Metrics t={t} select={setOpen} />}
    </div>
  );
}

// keep adds the items of a poll to the items seen before for the same
// trace, so that the trace does not go away when the live tail drops them.
function keep(
  k: { id: string; items: CapturedItem[] },
  id: string,
  items: CapturedItem[],
): CapturedItem[] {
  if (k.id !== id) {
    k.id = id;
    k.items = [];
  }
  k.items = mergeItems(k.items, items);
  return k.items;
}

export function TracePage(props: { query: URLSearchParams; live: boolean }): JSX.Element {
  const id = props.query.get("id") ?? "";
  const [text, setText] = useState(id);
  const kept = useRef<{ id: string; items: CapturedItem[] }>({ id: "", items: [] });
  const [data, err] = usePoll(
    () =>
      id
        ? api<{ items: CapturedItem[] }>("/traces/" + encodeURIComponent(id))
        : Promise.resolve({ items: [] }),
    [id],
    5000,
    props.live,
  );
  return (
    <div class="stack">
      <form
        class="inline"
        onSubmit={(e) => {
          e.preventDefault();
          location.hash = traceHref(text.trim());
        }}
      >
        <b>Trace</b>
        <input
          class="mono"
          style={{ width: "300px" }}
          placeholder="trace id (hex)"
          value={text}
          onInput={(e) => {
            setText(inputValue(e));
          }}
        />
        <button type="submit">Open</button>
        <span class="hint">Searches the live tails and every capture.</span>
        {id && (
          <>
            <a href={signalHref("traces", id)}>spans in Traces</a>
            <a href={signalHref("logs", id)}>logs in Logs</a>
          </>
        )}
      </form>
      <ErrorBanner text={err} />
      {!id && <div class="empty">Enter a trace id, or open one from a span, log or exemplar.</div>}
      {id && !data && !err && <Loading />}
      {id && data && (
        <TraceBody
          t={buildTrace(keep(kept.current, id, data.items))}
          span={props.query.get("span")}
        />
      )}
    </div>
  );
}
