// Tables shared by the overview and the destinations page.
import type { JSX } from "preact";

import { describeFilter } from "../lib/filters";
import { ago, fmtFill, fmtMs, fmtNum } from "../lib/format";
import {
  SIGNALS,
  type CaptureInfo,
  type DestConfig,
  type DestStatus,
  type Faults,
} from "../lib/types";
import { Pill, scrollRegion } from "./ui";

function faultsOn(f: Faults | undefined): boolean {
  if (!f || f.enabled === false) {
    return false;
  }
  return Boolean(
    f.latency ?? f.jitter ?? f.error_percent ?? f.timeout_percent ?? f.partial_percent,
  );
}

function endpointText(c: DestConfig): string {
  if (c.load_balance) {
    return c.load_balance.dns ? "dns:" + c.load_balance.dns : "load balanced";
  }
  return c.type === "blackhole" ? "black hole" : c.endpoint;
}

function Endpoint({ d }: { d: DestStatus }): JSX.Element {
  const lb = d.config.load_balance;
  const backends = d.backends ?? [];
  return (
    <td>
      <span class="mono nowrap">{endpointText(d.config)}</span>
      {d.config.type !== "blackhole" && (
        <div class="hint">
          {d.config.protocol}
          {lb && ` · by ${lb.routing ?? "trace_id"} · ${String(backends.length)} backends`}
        </div>
      )}
      {d.backends && <div class="hint mono">{d.backends.join(", ")}</div>}
    </td>
  );
}

// lastError is the hover text of the health cell. The text changes often,
// so it is not in the row, where it would move the layout.
export function lastError(d: DestStatus): string | undefined {
  return d.last_error ? `${d.last_error} · ${ago(d.last_error_at)}` : undefined;
}

function DestRow({
  d,
  actions,
}: {
  d: DestStatus;
  actions?: (d: DestStatus) => JSX.Element;
}): JSX.Element {
  return (
    <tr>
      <td>
        <span class="name-badges">
          <b>{d.config.name}</b>
          {d.config.primary && <Pill state="ok">primary</Pill>}
          {faultsOn(d.config.faults) && <Pill state="warn">faults</Pill>}
        </span>
      </td>
      <Endpoint d={d} />
      <td class="small" title={d.config.signals.join(", ")}>
        {d.config.signals.length === SIGNALS.length ? "all" : d.config.signals.join(", ")}
      </td>
      <td title={lastError(d)}>
        <Pill state={d.health}>{d.health}</Pill>
      </td>
      <td class="num">
        {fmtNum(d.sent_requests)}
        <div class="hint nowrap">{fmtNum(d.sent_items)} items</div>
      </td>
      <td class="num">
        {fmtNum(d.failed_requests)}
        {d.rejected_items > 0 && <div class="hint nowrap">{fmtNum(d.rejected_items)} rejected</div>}
      </td>
      <td class="num">{fmtNum(d.dropped_requests)}</td>
      <td class="num">{fmtNum(d.retries)}</td>
      <td class="num">{fmtFill(d.queue_depth, d.queue_capacity)}</td>
      <td class="num">{fmtMs(d.avg_latency_ms)}</td>
      {actions && <td>{actions(d)}</td>}
    </tr>
  );
}

const DEST_COLUMNS = ["Sent", "Failed", "Dropped", "Retries", "Queue", "Avg latency"];

export function DestTable(props: {
  dests: DestStatus[];
  actions?: (d: DestStatus) => JSX.Element;
}): JSX.Element {
  if (!props.dests.length) {
    return <div class="empty">No destinations.</div>;
  }
  return (
    <div class="table-wrap" {...scrollRegion("Destinations table")}>
      <table>
        <thead>
          <tr>
            <th>Name</th>
            <th>Endpoint</th>
            <th>Signals</th>
            <th>Health</th>
            {DEST_COLUMNS.map((c) => (
              <th key={c} class="num">
                {c}
              </th>
            ))}
            {props.actions && (
              <th>
                <span class="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {props.dests.map((d) => (
            <DestRow key={d.config.name} d={d} actions={props.actions} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

// DestStatusList is the short list of the Overview: name, health and counts.
// The Destinations stage of the Pipeline page has the full table.
export function DestStatusList({ dests }: { dests: DestStatus[] }): JSX.Element {
  if (!dests.length) {
    return <div class="empty">No destinations.</div>;
  }
  return (
    <table>
      <tbody>
        {dests.map((d) => (
          <tr key={d.config.name}>
            <td>
              <span class="name-badges">
                <b>{d.config.name}</b>
                {d.config.primary && <Pill state="ok">primary</Pill>}
                {faultsOn(d.config.faults) && <Pill state="warn">faults</Pill>}
              </span>
            </td>
            <td class="small hint">
              {fmtNum(d.sent_requests)} sent
              {d.failed_requests > 0 && ` · ${fmtNum(d.failed_requests)} failed`}
            </td>
            <td class="state" title={lastError(d)}>
              <Pill state={d.health}>{d.health}</Pill>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

// TailRow is the live tails of all signals in one row: they have no filter.
function TailRow({ tails }: { tails: CaptureInfo[] }): JSX.Element {
  const sum = (of: (c: CaptureInfo) => number): number => tails.reduce((n, c) => n + of(c), 0);
  const paused = tails.filter((c) => c.paused).length;
  return (
    <tr
      class="clickable"
      onClick={() => {
        location.hash = "#/traces?tab=captures";
      }}
    >
      <td class="nowrap">
        <b>Live tail</b>
      </td>
      <td class="nowrap">
        {tails.length} {tails.length === 1 ? "signal" : "signals"}
      </td>
      <td class="small trunc">everything, no filter</td>
      <td class="num">{fmtNum(sum((c) => c.matched))}</td>
      <td
        class="num"
        title={tails.map((c) => `${c.signal} ${fmtFill(c.buffered, c.capacity)}`).join(" · ")}
      >
        {fmtFill(
          sum((c) => c.buffered),
          sum((c) => c.capacity),
        )}
      </td>
      <td>
        {paused ? <Pill state="disabled">{paused} paused</Pill> : <Pill state="ok">capturing</Pill>}
      </td>
    </tr>
  );
}

// CaptureTable shows one row for the live tails, then the capture filters.
export function CaptureTable({ caps }: { caps: CaptureInfo[] }): JSX.Element {
  const tails = caps.filter((c) => c.tail);
  const own = caps.filter((c) => !c.tail);
  return (
    <div class="table-wrap" {...scrollRegion("Captures table")}>
      <table>
        <thead>
          <tr>
            <th>Capture</th>
            <th>Signal</th>
            <th>Filter</th>
            <th class="num">Matched</th>
            <th class="num">Buffered</th>
            <th>State</th>
          </tr>
        </thead>
        <tbody>
          {tails.length > 0 && <TailRow tails={tails} />}
          {own.map((c) => (
            <tr
              key={c.id}
              class="clickable"
              onClick={() => {
                location.hash = `#/${c.signal}?capture=${c.id}`;
              }}
            >
              <td class="nowrap">
                <b>{c.name}</b>
              </td>
              <td>{c.signal}</td>
              <td class="small trunc">{describeFilter(c)}</td>
              <td class="num">{fmtNum(c.matched)}</td>
              <td class="num">{fmtFill(c.buffered, c.capacity)}</td>
              <td>
                {c.paused ? (
                  <Pill state="disabled">paused</Pill>
                ) : (
                  <Pill state="ok">capturing</Pill>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
