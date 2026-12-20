// Services whose clocks do not agree with the proxy: items from the
// future, or much older than their arrival.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, HeadAction, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { ago, fmtNum } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import type { Signal } from "../lib/types";

interface SkewSource {
  signal: Signal;
  service: string;
  status: "ok" | "ahead" | "late";
  items: number;
  ahead: number;
  late: number;
  min_offset_ms: number;
  max_offset_ms: number;
  avg_offset_ms: number;
  example: string;
  last_seen: string;
}

export interface SkewReport {
  settings: { future_tolerance: string; max_delay: string };
  sources: SkewSource[];
  no_time: number;
  overflow: number;
}

const STATE: Record<string, string> = { ok: "ok", ahead: "error", late: "warn" };

// fmtOffset shows an offset: negative is ahead of the proxy clock.
export function fmtOffset(ms: number): string {
  const abs = Math.abs(ms);
  const v =
    abs >= 60_000
      ? `${(abs / 60_000).toFixed(1)} min`
      : abs >= 1000
        ? `${(abs / 1000).toFixed(1)} s`
        : `${String(abs)} ms`;
  return ms < 0 ? `${v} ahead` : `${v} old`;
}

function Settings(props: { rep: SkewReport; reload: () => void }): JSX.Element {
  const [tol, setTol] = useState(props.rep.settings.future_tolerance);
  const [delay, setDelay] = useState(props.rep.settings.max_delay);
  const [err, setErr] = useState("");
  const apply = async (): Promise<void> => {
    try {
      await api("/clockskew/settings", {
        method: "PUT",
        body: { future_tolerance: tol, max_delay: delay },
      });
      setErr("");
      props.reload();
    } catch (e) {
      setErr(String(e));
    }
  };
  return (
    <div class="inline" style={{ padding: "8px 12px" }}>
      <label class="field">
        Future tolerance
        <input
          value={tol}
          onInput={(e) => {
            setTol(inputValue(e));
          }}
        />
      </label>
      <label class="field">
        Max delay
        <input
          value={delay}
          onInput={(e) => {
            setDelay(inputValue(e));
          }}
        />
      </label>
      <button class="ghost small" onClick={() => void apply()}>
        Apply
      </button>
      {err && <span class="hint">{err}</span>}
    </div>
  );
}

function Row({ s }: { s: SkewSource }): JSX.Element {
  return (
    <tr>
      <td>
        <Pill state={STATE[s.status] ?? "warn"}>{s.status}</Pill>
      </td>
      <td class="mono trunc">
        {s.service || "–"}
        {s.example && <div class="hint trunc">e.g. {s.example}</div>}
      </td>
      <td class="num">{fmtNum(s.items)}</td>
      <td class="num">{fmtNum(s.ahead)}</td>
      <td class="num">{fmtNum(s.late)}</td>
      <td class="small">{fmtOffset(s.min_offset_ms)}</td>
      <td class="small">{fmtOffset(s.avg_offset_ms)}</td>
      <td class="small">{fmtOffset(s.max_offset_ms)}</td>
      <td class="small hint">{ago(s.last_seen)}</td>
    </tr>
  );
}

export function ClockSkew(props: { signal: Signal; live: boolean }): JSX.Element {
  const { signal, live } = props;
  const [rep, err, reload] = usePoll(
    () => api<SkewReport>(`/clockskew?signal=${signal}`),
    [signal],
    3000,
    live,
  );
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const clear = async (): Promise<void> => {
    await api(`/clockskew?signal=${signal}`, { method: "DELETE" });
    reload();
  };
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          Clock skew by service · offset = receive time − item time
          {rep.no_time > 0 && ` · ${fmtNum(rep.no_time)} items without a time`}
        </h2>
        <HeadAction icon="clear" label="Clear" onClick={() => void clear()} />
      </div>
      <Settings rep={rep} reload={reload} />
      {rep.sources.length === 0 ? (
        <div class="empty">No items yet.</div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Clock</th>
              <th>Service</th>
              <th class="num">Items</th>
              <th class="num">Ahead</th>
              <th class="num">Late</th>
              <th>Newest</th>
              <th>Average</th>
              <th>Oldest</th>
              <th>Last seen</th>
            </tr>
          </thead>
          <tbody>
            {rep.sources.map((s) => (
              <Row key={s.signal + s.service} s={s} />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
