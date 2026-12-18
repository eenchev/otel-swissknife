// Capture diff: compares two captures, or two time windows, of one
// signal. It shows the attributes, names and scopes that only one side
// has, and the changes of cardinality.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { ErrorBanner, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import type { DiffAttribute, DiffChange, DiffName, DiffResult, DiffWindow } from "../lib/diffTypes";
import { fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { CaptureInfo, Signal } from "../lib/types";

const CHANGE_STATE: Record<DiffChange, string> = { missing: "error", new: "ok", changed: "warn" };
const CHANGE_TEXT: Record<DiffChange, string> = {
  missing: "missing in B",
  new: "new in B",
  changed: "changed",
};

export function delta(n: number | undefined): string {
  if (!n) {
    return "–";
  }
  return (n > 0 ? "+" : "") + fmtNum(n);
}

// plural is the title of the names table.
export function plural(kind: string): string {
  const s = kind === "severity" ? "Severities" : `${kind}s`;
  return s.charAt(0).toUpperCase() + s.slice(1);
}

// isoTime makes an RFC 3339 time from a datetime-local value.
export function isoTime(local: string): string | undefined {
  if (!local) {
    return undefined;
  }
  const d = new Date(local);
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}

function ChangePill({ c }: { c: DiffChange }): JSX.Element {
  return <Pill state={CHANGE_STATE[c]}>{CHANGE_TEXT[c]}</Pill>;
}

export interface WindowForm {
  capture: string;
  from: string;
  to: string;
}

export function toWindow(w: WindowForm): DiffWindow {
  return { capture: w.capture, from: isoTime(w.from), to: isoTime(w.to) };
}

// WindowPicker picks a capture and an optional time window, in one form grid.
export function WindowPicker(props: {
  side: string;
  label?: string;
  captures: CaptureInfo[];
  value: WindowForm;
  onChange: (w: WindowForm) => void;
}): JSX.Element {
  const { side, captures, value, onChange } = props;
  return (
    <div class="form-grid">
      <label class="field">
        {props.label ?? `Capture ${side}`}
        <select
          aria-label={`Capture ${side}`}
          value={value.capture}
          onChange={(e) => {
            onChange({ ...value, capture: inputValue(e) });
          }}
        >
          {captures.map((c) => (
            <option key={c.id} value={c.id}>
              {c.tail ? "Live tail" : c.name || c.id}
            </option>
          ))}
        </select>
      </label>
      <label class="field">
        From
        <input
          type="datetime-local"
          step={1}
          aria-label={`From ${side}`}
          value={value.from}
          onInput={(e) => {
            onChange({ ...value, from: inputValue(e) });
          }}
        />
      </label>
      <label class="field">
        To
        <input
          type="datetime-local"
          step={1}
          aria-label={`To ${side}`}
          value={value.to}
          onInput={(e) => {
            onChange({ ...value, to: inputValue(e) });
          }}
        />
      </label>
    </div>
  );
}

function Attributes({ rows }: { rows: DiffAttribute[] }): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h3>
          Attributes · {fmtNum(rows.length)} {rows.length === 1 ? "difference" : "differences"}
        </h3>
      </div>
      {rows.length === 0 ? (
        <div class="empty">The attribute keys and their cardinality are the same.</div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Change</th>
              <th>Level</th>
              <th>Key</th>
              <th class="num">Items A</th>
              <th class="num">Items B</th>
              <th class="num">Distinct A</th>
              <th class="num">Distinct B</th>
              <th class="num">Delta</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.level + r.key}>
                <td>
                  <ChangePill c={r.change} />
                </td>
                <td class="small">{r.level}</td>
                <td class="mono trunc">{r.key}</td>
                <td class="num">{fmtNum(r.items_a)}</td>
                <td class="num">{fmtNum(r.items_b)}</td>
                <td class="num">{fmtNum(r.distinct_a)}</td>
                <td class="num">
                  {fmtNum(r.distinct_b)}
                  {r.capped && "+"}
                </td>
                <td class="num">{delta(r.delta)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

function keys(n: DiffName): string {
  const parts = [];
  if (n.missing_keys?.length) {
    parts.push(`missing: ${n.missing_keys.join(", ")}`);
  }
  if (n.new_keys?.length) {
    parts.push(`new: ${n.new_keys.join(", ")}`);
  }
  return parts.join(" · ");
}

function Names(props: { title: string; rows: DiffName[]; series: boolean }): JSX.Element {
  const { title, rows, series } = props;
  return (
    <div class="card flush">
      <div class="head">
        <h3>
          {title} · {fmtNum(rows.length)} {rows.length === 1 ? "difference" : "differences"}
        </h3>
      </div>
      {rows.length === 0 ? (
        <div class="empty">Both sides have the same {title.toLowerCase()}.</div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Change</th>
              <th>Name</th>
              <th class="num">Items A</th>
              <th class="num">Items B</th>
              {series && <th class="num">Series A</th>}
              {series && <th class="num">Series B</th>}
              {series && <th class="num">Delta</th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.name}>
                <td>
                  <ChangePill c={r.change} />
                </td>
                <td class="mono trunc">
                  {r.name || "(empty)"}
                  {keys(r) && <div class="hint trunc">{keys(r)}</div>}
                </td>
                <td class="num">{fmtNum(r.count_a)}</td>
                <td class="num">{fmtNum(r.count_b)}</td>
                {series && <td class="num">{fmtNum(r.series_a ?? 0)}</td>}
                {series && (
                  <td class="num">
                    {fmtNum(r.series_b ?? 0)}
                    {r.capped && "+"}
                  </td>
                )}
                {series && <td class="num">{delta(r.delta)}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

export function useCaptures(signal: Signal): CaptureInfo[] {
  const [captures, setCaptures] = useState<CaptureInfo[]>([]);
  useEffect(() => {
    api<{ captures: CaptureInfo[] }>(`/captures?signal=${signal}`).then(
      (r) => {
        setCaptures(r.captures);
      },
      () => {
        setCaptures([]);
      },
    );
  }, [signal]);
  return captures;
}

function Result({ res }: { res: DiffResult }): JSX.Element {
  return (
    <>
      <div class="hint">
        A: {fmtNum(res.a.items)} items · B: {fmtNum(res.b.items)} items
        {res.truncated && " · Only the first 500 rows of each list are shown."}
      </div>
      <Names title={plural(res.name_kind)} rows={res.names} series={res.signal === "metrics"} />
      <Attributes rows={res.attributes} />
      <Names title="Scopes" rows={res.scopes} series={false} />
    </>
  );
}

export function CaptureDiff({ signal }: { signal: Signal }): JSX.Element {
  const tail = `tail-${signal}`;
  const captures = useCaptures(signal);
  const [a, setA] = useState<WindowForm>({ capture: tail, from: "", to: "" });
  const [b, setB] = useState<WindowForm>({ capture: tail, from: "", to: "" });
  const [res, setRes] = useState<DiffResult | null>(null);
  const [err, setErr] = useState("");
  const run = async (): Promise<void> => {
    try {
      setRes(
        await api<DiffResult>("/captures/diff", {
          method: "POST",
          body: { signal, a: toWindow(a), b: toWindow(b) },
        }),
      );
      setErr("");
    } catch (e) {
      setErr(message(e));
    }
  };
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h3>
            Compare captures
            <Help doc="capture-diff.md">
              A is the baseline. Pick two captures, or one capture with two time windows. An empty
              time is no limit.
            </Help>
          </h3>
        </div>
        <div class="stack">
          <WindowPicker side="A" captures={captures} value={a} onChange={setA} />
          <WindowPicker side="B" captures={captures} value={b} onChange={setB} />
        </div>
        <div class="inline" style={{ marginTop: "12px" }}>
          <button class="primary" onClick={() => void run()}>
            Compare
          </button>
        </div>
        <ErrorBanner text={err} />
      </div>
      {res && <Result res={res} />}
    </div>
  );
}
