// Items that the proxy receives more than one time: double exporters,
// retries and loops.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, HeadAction, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { ago, fmtNum } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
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

function Settings(props: { rep: DupReport; reload: () => void }): JSX.Element {
  const [win, setWin] = useState(props.rep.settings.window);
  const [maxItems, setMax] = useState(String(props.rep.settings.max_items));
  const [err, setErr] = useState("");
  const apply = async (): Promise<void> => {
    try {
      await api("/duplicates/settings", {
        method: "PUT",
        body: { window: win, max_items: Number(maxItems) },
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
        Window
        <input
          value={win}
          onInput={(e) => {
            setWin(inputValue(e));
          }}
        />
      </label>
      <label class="field">
        Max items
        <input
          value={maxItems}
          onInput={(e) => {
            setMax(inputValue(e));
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
  const { signal, live } = props;
  const [rep, err, reload] = usePoll(
    () => api<DupReport>(`/duplicates?signal=${signal}`),
    [signal],
    3000,
    live,
  );
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const clear = async (): Promise<void> => {
    await api(`/duplicates?signal=${signal}`, { method: "DELETE" });
    reload();
  };
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          Duplicates by service · {fmtNum(rep.remembered)} items in memory
          {rep.forgotten > 0 && ` · ${fmtNum(rep.forgotten)} forgotten early: increase Max items`}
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
              <th>State</th>
              <th>Service</th>
              <th class="num">Items</th>
              <th class="num">Duplicates</th>
              <th class="num">Ratio</th>
              <th>Where</th>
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
