// Recent export requests and what every destination answered.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { DetailPane } from "../components/detailPane";
import { FilterMenu } from "../components/popover";
import { ErrorBanner, HeadAction, Headers, Pill } from "../components/ui";
import { api } from "../lib/api";
import { onMain } from "../lib/features";
import { fmtBytes, fmtCount, fmtNum, fmtTime } from "../lib/format";
import { useAttempt, usePoll } from "../lib/hooks";
import { rowKey } from "../lib/keys";
import type { BatchInfo } from "../lib/batchTypes";
import type { DestAnswer, RequestInfo, RequestSource, Signal } from "../lib/types";
import { Select } from "../components/select";

export function StatusSelect(props: {
  value: string;
  onChange: (v: string) => void;
  any: string;
}): JSX.Element {
  return (
    <Select
      value={props.value}
      aria-label="Backend answer"
      title="Backend answer for the request"
      options={[
        { value: "", label: props.any },
        { value: "pending", label: "pending" },
        { value: "ok", label: "ok" },
        { value: "partial", label: "partial" },
        { value: "error", label: "error" },
        { value: "none", label: "no destination" },
      ]}
      onChange={props.onChange}
    />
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
      <td class="small trunc" title={[r.peer, r.user_agent].filter(Boolean).join(" · ")}>
        {r.peer}
        {r.user_agent && <span class="hint"> · {r.user_agent}</span>}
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

const PAGE = 50;

/** matches is true when the client, the user agent or the transport has the text. */
export function matches(r: RequestInfo, q: string): boolean {
  const t = q.trim().toLowerCase();
  return !t || [r.peer, r.user_agent, r.transport].some((v) => v?.toLowerCase().includes(t));
}

// RequestBar is the search and the Filters menu, like the bar of Items.
function RequestBar(props: {
  q: string;
  setQ: (q: string) => void;
  status: string;
  setStatus: (s: string) => void;
}): JSX.Element {
  return (
    <div class="inline item-toolbar">
      <input
        type="search"
        aria-label="Search requests"
        placeholder="Search client or user agent…"
        value={props.q}
        class="grow"
        onInput={(e) => {
          props.setQ(e.currentTarget.value);
        }}
      />
      <FilterMenu count={props.status ? 1 : 0}>
        <label class="field">
          Backend answer
          <StatusSelect value={props.status} onChange={props.setStatus} any="Any backend answer" />
        </label>
      </FilterMenu>
    </div>
  );
}

/**
 * useOpenRequest is the open request. It keeps the last state of a request
 * that newer ones pushed out of the list, so the detail does not close while
 * you read it.
 */
export function useOpenRequest(all: RequestInfo[], open: number | null): RequestInfo | undefined {
  const [kept, setKept] = useState<RequestInfo | undefined>(undefined);
  const now = all.find((r) => r.id === open);
  if (now && now !== kept) {
    setKept(now);
  }
  return now ?? (kept?.id === open ? kept : undefined);
}

export function Requests({ signal, live }: { signal: Signal; live: boolean }): JSX.Element {
  const [status, setStatus] = useState("");
  const [q, setQ] = useState("");
  const [open, setOpen] = useState<number | null>(null);
  // The newest 50 first, then 50 more for each click, as far as the store
  // keeps records.
  const [limit, setLimit] = useState(PAGE);
  const path = `/requests/${signal}?limit=${String(limit)}${status ? "&status=" + status : ""}`;
  const [data, err, reload] = usePoll(
    () => api<{ requests: RequestInfo[] }>(path),
    [signal, status, limit],
    2000,
    live,
  );
  const all = data?.requests ?? [];
  const reqs = all.filter((r) => matches(r, q));
  const sel = useOpenRequest(all, open);
  const [clearErr, attempt] = useAttempt();
  const clear = async (): Promise<void> => {
    await api(`/requests/${signal}`, { method: "DELETE" });
    reload();
  };
  return (
    <div class="split">
      <div class="card flush">
        <div class="head">
          <h2>Recent export requests</h2>
          <HeadAction
            icon="clear"
            label="Clear"
            title={onMain() ? "Hide the requests from before now, on Main only" : undefined}
            onClick={() => {
              attempt(clear);
            }}
          />
        </div>
        <div class="request-bar">
          <RequestBar q={q} setQ={setQ} status={status} setStatus={setStatus} />
        </div>
        <ErrorBanner text={err ?? clearErr} />
        <RequestTable reqs={reqs} open={open} setOpen={setOpen} />
        {all.length >= limit && (
          <div class="inline pad-wide">
            <button
              class="ghost"
              onClick={() => {
                setLimit(limit + PAGE);
              }}
            >
              Load {PAGE} older requests
            </button>
          </div>
        )}
      </div>
      <DetailPane
        open={sel !== undefined}
        onClose={() => {
          setOpen(null);
        }}
        label="Request detail"
      >
        {sel && <RequestDetail r={sel} />}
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
        {d.rejected ? <div>{fmtCount(d.rejected, "item")} rejected</div> : null}
        {d.batch && <BatchLine b={d.batch} />}
        {d.error && <div class="text-bad break-word">{d.error}</div>}
      </td>
    </tr>
  );
}

// BatchLine says which batch the answer is for.
export function BatchLine({ b }: { b: BatchInfo }): JSX.Element {
  return (
    <div class="hint">
      answer to batch #{b.id}: {fmtCount(b.requests, "request")}, {fmtCount(b.items, "item")},{" "}
      {fmtBytes(b.bytes)}
    </div>
  );
}

// DestAnswers lists what each destination answered for a request.
export function DestAnswers({ r }: { r: RequestInfo }): JSX.Element {
  if (r.status === "pending" && r.destinations.length === 0) {
    return <div class="hint">Waiting for the backend answers from the ingestor.</div>;
  }
  if (r.status === "unknown") {
    return (
      <div class="hint">
        Not known: the ingestor stopped or dropped the result before it told the answers.
      </div>
    );
  }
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
      <h2>Request #{r.id}</h2>
      <div class="kv mt-3">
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
      {r.source && <SourceRows s={r.source} />}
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

/** SourceRows shows the ingestor that admitted a request in distributed mode. */
function SourceRows({ s }: { s: RequestSource }): JSX.Element {
  return (
    <>
      <div class="section-title">Ingest source</div>
      <div class="kv">
        <span>ingestor</span>
        <span>{s.ingestor_id}</span>
        <span>boot</span>
        <span>{s.boot_id ?? "–"}</span>
        <span>event id</span>
        <span class="mono">{s.event_id || "–"}</span>
        <span>protocol</span>
        <span>{[s.protocol, s.transport, s.encoding].filter(Boolean).join(" / ") || "–"}</span>
      </div>
    </>
  );
}
