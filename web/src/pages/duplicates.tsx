// Items that the proxy receives more than one time: double exporters,
// retries and loops.
import type { JSX } from "preact";

import { FindingsCard, SettingsForm, useReport, Waiting } from "../components/findings";
import { Pill } from "../components/ui";
import { ago, fmtNum } from "../lib/format";
import type { Signal } from "../lib/types";

export interface DupSource {
  signal: Signal;
  service: string;
  items: number;
  duplicates: number;
  same_request: number;
  example: string;
  last_seen: string;
}

export interface DupReport {
  /** reset_at is the clear of Main, if any. */
  reset_at?: string;
  settings: { window: string; max_items: number };
  sources: DupSource[];
  remembered: number;
  forgotten: number;
  overflow: number;
}

// cause tells where the duplicates probably come from.
export function cause(s: DupSource): string {
  if (s.duplicates === 0) {
    return "";
  }
  if (s.same_request === s.duplicates) {
    return "in one request";
  }
  return s.same_request > 0 ? "in one request and in later requests" : "in later requests";
}

function Row({ s }: { s: DupSource }): JSX.Element {
  const pct = s.items > 0 ? (100 * s.duplicates) / s.items : 0;
  return (
    <tr>
      <td>
        <Pill state={s.duplicates > 0 ? "warn" : "ok"}>
          {s.duplicates > 0 ? "duplicates" : "ok"}
        </Pill>
      </td>
      <td class="mono trunc">
        {s.service || "–"}
        {s.example && <div class="hint trunc">e.g. {s.example}</div>}
      </td>
      <td class="num">{fmtNum(s.items)}</td>
      <td class="num">{fmtNum(s.duplicates)}</td>
      <td class="num">{pct.toFixed(1)}%</td>
      <td class="small">{cause(s)}</td>
      <td class="small hint">{ago(s.last_seen)}</td>
    </tr>
  );
}

export function Duplicates(props: { signal: Signal; live: boolean }): JSX.Element {
  const { rep, err, reload, clear } = useReport<DupReport>("/duplicates", props.signal, props.live);
  if (!rep) {
    return <Waiting err={err} />;
  }
  return (
    <FindingsCard
      resetAt={rep.reset_at}
      title={
        <>
          Duplicates by service · {fmtNum(rep.remembered)} items in memory
          {rep.forgotten > 0 && ` · ${fmtNum(rep.forgotten)} forgotten early: increase Max items`}
        </>
      }
      clear={clear}
      columns={[
        "State",
        "Service",
        ["Items", "num"],
        ["Duplicates", "num"],
        ["Ratio", "num"],
        "Where",
        "Last seen",
      ]}
      rows={rep.sources}
      empty="No items yet."
      rowKey={(s) => s.signal + s.service}
      row={(s) => <Row s={s} />}
    >
      <SettingsForm
        field="duplicates"
        path="/duplicates/settings"
        fields={[
          ["Window", "window"],
          ["Max items", "max_items", "number"],
        ]}
        values={rep.settings}
        reload={reload}
      />
    </FindingsCard>
  );
}
