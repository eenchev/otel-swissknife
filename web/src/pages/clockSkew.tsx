// Services whose clocks do not agree with the proxy: items from the
// future, or much older than their arrival.
import type { JSX } from "preact";

import { FindingsCard, SettingsForm, useReport, Waiting } from "../components/findings";
import { Pill } from "../components/ui";
import { ago, fmtNum } from "../lib/format";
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
  /** reset_at is the clear of Main, if any. */
  reset_at?: string;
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
  const { rep, err, reload, clear } = useReport<SkewReport>("/clockskew", props.signal, props.live);
  if (!rep) {
    return <Waiting err={err} />;
  }
  return (
    <FindingsCard
      resetAt={rep.reset_at}
      title={
        <>
          Clock skew by service · offset = receive time − item time
          {rep.no_time > 0 && ` · ${fmtNum(rep.no_time)} items without a time`}
        </>
      }
      clear={clear}
      columns={[
        "Clock",
        "Service",
        ["Items", "num"],
        ["Ahead", "num"],
        ["Late", "num"],
        "Newest",
        "Average",
        "Oldest",
        "Last seen",
      ]}
      rows={rep.sources}
      empty="No items yet."
      rowKey={(s) => s.signal + s.service}
      row={(s) => <Row s={s} />}
    >
      <SettingsForm
        field="clock_skew"
        path="/clockskew/settings"
        fields={[
          ["Future tolerance", "future_tolerance"],
          ["Max delay", "max_delay"],
        ]}
        values={rep.settings}
        reload={reload}
      />
    </FindingsCard>
  );
}
