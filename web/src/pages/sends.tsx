// The composer's sends and what each backend answered.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Headers, Pill } from "../components/ui";
import { fmtBytes, fmtTime, prettyJSON } from "../lib/format";
import type { StepStatus } from "../lib/processors";
import type { Attempt, SendResult } from "../lib/types";

function summaryPills(attempts: Attempt[]): JSX.Element[] {
  const counts: Record<string, number> = {};
  for (const a of attempts) {
    counts[a.state] = (counts[a.state] ?? 0) + 1;
  }
  return Object.entries(counts).map(([k, v]) => (
    <Pill key={k} state={k}>
      {v > 1 ? String(v) + "× " : ""}
      {k}
    </Pill>
  ));
}

export function Sends(props: {
  list: SendResult[];
  open: number | null;
  setOpen: (id: number) => void;
}): JSX.Element {
  const sel = props.list.find((r) => r.id === props.open);
  return (
    <div class="stack detail">
      <div class="card flush">
        <div class="head">
          <h3>Sends</h3>
        </div>
        {props.list.length === 0 ? (
          <div class="empty">Nothing sent yet.</div>
        ) : (
          <table>
            <tbody>
              {props.list.map((r) => (
                <tr
                  key={r.id}
                  class={sel?.id === r.id ? "clickable selected" : "clickable"}
                  onClick={() => {
                    props.setOpen(r.id);
                  }}
                >
                  <td class="mono">{fmtTime(r.at)}</td>
                  <td class="small">
                    {r.origin} · {r.signal} · {r.items} items
                  </td>
                  <td class="small trunc">{r.target}</td>
                  <td>{summaryPills(r.attempts)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      {sel && (
        <div class="card">
          <SendDetail r={sel} />
        </div>
      )}
    </div>
  );
}

function AttemptRow({ a, signal }: { a: Attempt; signal: string }): JSX.Element {
  return (
    <tr>
      <td class="small">#{a.seq}</td>
      <td>
        <Pill state={a.state} />
      </td>
      <td class="small">
        {a.code && (
          <>
            <code>{a.code}</code>{" "}
          </>
        )}
        {a.latency_ms.toFixed(1)} ms
        {a.request_id && (
          <>
            {" · "}
            <a href={`#/${signal}?tab=requests`}>request #{a.request_id}</a>
          </>
        )}
        {a.rejected ? (
          <div>
            {a.rejected} items rejected{a.partial_message ? ": " + a.partial_message : ""}
          </div>
        ) : null}
        {a.error && <div style={{ color: "var(--bad)", wordBreak: "break-word" }}>{a.error}</div>}
        {a.response_body && (
          <pre class="json" style={{ marginTop: "4px" }}>
            {a.response_body}
          </pre>
        )}
      </td>
    </tr>
  );
}

function Reproduce({ cmd }: { cmd: string }): JSX.Element {
  return (
    <>
      <div class="section-title">Reproduce</div>
      <pre class="json" style={{ maxHeight: "140px", overflow: "auto" }}>
        {cmd}
      </pre>
      <button
        class="ghost"
        style={{ marginTop: "4px" }}
        onClick={() => void navigator.clipboard.writeText(cmd)}
      >
        Copy command
      </button>
    </>
  );
}

// StepsTable shows what each custom step did over all attempts.
function StepsTable({ steps }: { steps: StepStatus[] }): JSX.Element {
  return (
    <>
      <div class="section-title">Custom steps</div>
      <table>
        <tbody>
          {steps.map((st) => (
            <tr key={st.name}>
              <td class="small">
                {st.name} <span class="hint">({st.type})</span>
              </td>
              <td class="small">
                {st.disabled
                  ? "disabled"
                  : `${String(st.items)} items · ${String(st.dropped)} dropped · ${String(st.errors)} errors`}
                {st.last_error && <div style={{ color: "var(--bad)" }}>{st.last_error}</div>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </>
  );
}

function SendDetail({ r }: { r: SendResult }): JSX.Element {
  const [showBody, setShowBody] = useState(false);
  return (
    <div>
      <h3>Send #{r.id}</h3>
      <div class="kv" style={{ marginTop: "10px" }}>
        <span>route</span>
        <span>{r.route}</span>
        <span>target</span>
        <span>
          {r.target}
          {r.protocol ? " (" + r.protocol + ")" : ""}
        </span>
        {r.url && <span>url</span>}
        {r.url && <span>{r.url}</span>}
        <span>items</span>
        <span>
          {r.items}
          {r.items_in !== undefined && ` (${String(r.items_in)} before the custom steps)`}
        </span>
        <span>size</span>
        <span>{fmtBytes(r.bytes)} (protobuf)</span>
      </div>
      {r.steps && <StepsTable steps={r.steps} />}
      <div class="section-title">Backend answers</div>
      <table>
        <tbody>
          {r.attempts.map((a) => (
            <AttemptRow key={a.seq} a={a} signal={r.signal} />
          ))}
        </tbody>
      </table>
      {r.headers && <div class="section-title">Headers sent</div>}
      {r.headers && <Headers headers={r.headers} />}
      {r.reproduce && <Reproduce cmd={r.reproduce} />}
      <div class="section-title">Request sent</div>
      <button
        class="ghost"
        onClick={() => {
          setShowBody(!showBody);
        }}
      >
        {showBody ? "Hide" : "Show"} OTLP/JSON body
      </button>
      {showBody && (
        <pre class="json" style={{ marginTop: "6px" }}>
          {prettyJSON(r.body)}
        </pre>
      )}
    </div>
  );
}
