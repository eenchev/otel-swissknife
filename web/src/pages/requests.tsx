// Recent export requests and what every destination answered.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { DetailPane } from "../components/detailPane";
import { ErrorBanner, Headers, Pill } from "../components/ui";
import { api } from "../lib/api";
import { fmtBytes, fmtNum, fmtTime } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import { rowKey } from "../lib/keys";
import type { BatchInfo } from "../lib/batchTypes";
import type { DestAnswer, RequestInfo, Signal } from "../lib/types";

export function StatusSelect(props: {
  value: string;
  onChange: (v: string) => void;
  any: string;
}): JSX.Element {
  return (
    <select
      value={props.value}
      aria-label="Backend answer"
      title="Backend answer for the request"
      onChange={(e) => {
        props.onChange(inputValue(e));
      }}
    >
      <option value="">{props.any}</option>
      <option value="pending">pending</option>
      <option value="ok">ok</option>
      <option value="partial">partial</option>
      <option value="error">error</option>
      <option value="none">no destination</option>
    </select>
  );
}

function RequestRow(props: { r: RequestInfo; selected: boolean; onOpen: () => void }): JSX.Element {
  const { r } = props;
  return (
    <tr
      class={props.selected ? "clickable selected" : "clickable"}
      tabIndex={0}
      aria-selected={props.selected}
      onClick={props.onOpen}
      onKeyDown={(e) => {
        rowKey(e, props.onOpen);
      }}
    >
      <td class="mono">{fmtTime(r.received)}</td>
      <td class="small">{r.transport}</td>
      <td class="small trunc">
        {r.peer}
        <div class="hint trunc">{r.user_agent}</div>
      </td>
      <td class="num">{fmtNum(r.items)}</td>
      <td class="num">{fmtBytes(r.bytes)}</td>
      <td>
        <Pill state={r.status}>{r.status === "none" ? "no destination" : r.status}</Pill>
      </td>
    </tr>
  );
}

function RequestTable(props: {
  reqs: RequestInfo[];
  open: number | null;
  setOpen: (id: number) => void;
}): JSX.Element {
  if (props.reqs.length === 0) {
    return <div class="empty">No requests yet.</div>;
  }
  return (
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Received</th>
            <th>Transport</th>
            <th>Client</th>
            <th class="num">Items</th>
            <th class="num">Size</th>
            <th>Backend answer</th>
          </tr>
        </thead>
        <tbody>
          {props.reqs.map((r) => (
            <RequestRow
              key={r.id}
              r={r}
              selected={props.open === r.id}
              onOpen={() => {
                props.setOpen(r.id);
              }}
            />
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Requests({ signal, live }: { signal: Signal; live: boolean }): JSX.Element {
  const [status, setStatus] = useState("");
  const [open, setOpen] = useState<number | null>(null);
  const path = `/requests/${signal}?limit=200${status ? "&status=" + status : ""}`;
  const [data, err, reload] = usePoll(
    () => api<{ requests: RequestInfo[] }>(path),
    [signal, status],
    2000,
    live,
  );
  const reqs = data?.requests ?? [];
  const sel = reqs.find((r) => r.id === open);
  const clear = async (): Promise<void> => {
    await api(`/requests/${signal}`, { method: "DELETE" });
    reload();
  };
  return (
    <div class="split">
      <div class="card flush">
        <div class="head">
          <h3>Recent export requests</h3>
          <div class="inline">
            <StatusSelect value={status} onChange={setStatus} any="All" />
            <button class="ghost" onClick={() => void clear()}>
              Clear
            </button>
          </div>
        </div>
        <ErrorBanner text={err} />
        <RequestTable reqs={reqs} open={open} setOpen={setOpen} />
      </div>
      <DetailPane
        open={sel !== undefined}
        onClose={() => {
          setOpen(null);
        }}
        label="Request detail"
      >
        {sel ? (
          <RequestDetail r={sel} />
        ) : (
          <div class="empty">
            Select a request to see its headers and what every destination answered.
          </div>
        )}
      </DetailPane>
    </div>
  );
}

function AnswerRow({ d }: { d: DestAnswer }): JSX.Element {
  return (
    <tr>
      <td>
        <b>{d.destination}</b>
      </td>
      <td>
        <Pill state={d.state} />
      </td>
      <td class="small">
        {d.code && (
          <>
            <code>{d.code}</code>{" "}
          </>
        )}
        {d.latency_ms ? d.latency_ms.toFixed(1) + " ms" : ""}
        {d.attempts > 1 ? ` · ${String(d.attempts)} attempts` : ""}
        {d.rejected ? <div>{d.rejected} items rejected</div> : null}
        {d.batch && <BatchLine b={d.batch} />}
        {d.error && <div style={{ color: "var(--bad)", wordBreak: "break-word" }}>{d.error}</div>}
      </td>
    </tr>
  );
}

// BatchLine says which batch the answer is for.
export function BatchLine({ b }: { b: BatchInfo }): JSX.Element {
  return (
    <div class="hint">
      answer to batch #{b.id}: {b.requests} requests, {b.items} items, {fmtBytes(b.bytes)}
    </div>
  );
}

// DestAnswers lists what each destination answered for a request.
export function DestAnswers({ r }: { r: RequestInfo }): JSX.Element {
  if (r.destinations.length === 0) {
    return <div class="hint">Not forwarded (no destination wants {r.signal}).</div>;
  }
  return (
    <table>
      <tbody>
        {r.destinations.map((d) => (
          <AnswerRow key={d.destination} d={d} />
        ))}
      </tbody>
    </table>
  );
}

export function RequestDetail({ r }: { r: RequestInfo }): JSX.Element {
  return (
    <div>
      <h3>Request #{r.id}</h3>
      <div class="kv" style={{ marginTop: "10px" }}>
        <span>received</span>
        <span>{new Date(r.received).toISOString()}</span>
        <span>transport</span>
        <span>{r.transport}</span>
        <span>client</span>
        <span>{r.peer ?? "–"}</span>
        <span>user agent</span>
        <span>{r.user_agent ?? "–"}</span>
        <span>items</span>
        <span>{r.items}</span>
        <span>size</span>
        <span>{fmtBytes(r.bytes)}</span>
      </div>
      <div class="section-title">Destinations</div>
      <DestAnswers r={r} />
      {r.headers && (
        <>
          <div class="section-title">Inbound headers</div>
          <Headers headers={r.headers} />
        </>
      )}
    </div>
  );
}
