// Cardinality explorer: series per metric, and which attributes make them.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, HeadAction, Loading, Pill, scrollRegion } from "../components/ui";
import { onMain } from "../lib/features";
import { api } from "../lib/api";
import { ago, fmtNum, fmtTime } from "../lib/format";
import { inputValue, useAttempt, usePoll } from "../lib/hooks";
import type { CardAttribute, CardDetail, CardMetric, CardOverview, Limits } from "../lib/types";

// An attribute with this many values is likely to blow up series counts,
// when limits.max_attribute_values is not set.
const HIGH = 100;

// isHigh uses the limit of the checks, so that both agree.
function isHigh(k: CardAttribute, limit: number): boolean {
  return limit > 0 ? k.distinct + (k.capped ? 1 : 0) > limit : k.distinct >= HIGH;
}

export function count(n: number, capped: boolean): string {
  return fmtNum(n) + (capped ? "+" : "");
}

function Bar(props: { value: number; max: number; text: string }): JSX.Element {
  return (
    <td class="bar-cell">
      <div
        class="bar"
        style={{ width: String((props.value / Math.max(1, props.max)) * 100) + "%" }}
      />
      <span>{props.text}</span>
    </td>
  );
}

function MetricTable(props: {
  metrics: CardMetric[];
  open: string | null;
  setOpen: (n: string) => void;
}): JSX.Element {
  const max = Math.max(1, ...props.metrics.map((m) => m.series));
  if (props.metrics.length === 0) {
    return <div class="empty">No metrics yet.</div>;
  }
  return (
    <table>
      <thead>
        <tr>
          <th>Metric</th>
          <th>Type</th>
          <th>Series</th>
          <th class="num">Attributes</th>
          <th class="num">Data points</th>
        </tr>
      </thead>
      <tbody>
        {props.metrics.map((m) => (
          <tr
            key={m.name}
            class={props.open === m.name ? "clickable selected" : "clickable"}
            onClick={() => {
              props.setOpen(m.name);
            }}
          >
            <td class="mono trunc">{m.name}</td>
            <td class="small">{m.type}</td>
            <Bar value={m.series} max={max} text={count(m.series, m.series_capped)} />
            <td class="num">{fmtNum(m.attributes)}</td>
            <td class="num">{fmtNum(m.points)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function AttrRow({ k, max, limit }: { k: CardAttribute; max: number; limit: number }): JSX.Element {
  return (
    <tr>
      <td class="mono trunc">
        {k.key} {k.resource && <Pill state="idle">resource</Pill>}{" "}
        {isHigh(k, limit) && <Pill state="error">high</Pill>}
      </td>
      <Bar value={k.distinct} max={max} text={count(k.distinct, k.capped)} />
      <td class="small">
        {k.top.map((v) => (
          <span key={v.value} class="chip mono" title={fmtNum(v.points) + " data points"}>
            {v.value || '""'} <span class="hint">{fmtNum(v.points)}</span>
          </span>
        ))}
        {k.distinct > k.top.length && <span class="hint">…</span>}
      </td>
    </tr>
  );
}

function MetricDetail(props: { name: string; live: boolean; limit: number }): JSX.Element {
  const [d, err] = usePoll(
    () => api<CardDetail>("/cardinality/metric?name=" + encodeURIComponent(props.name)),
    [props.name],
    5000,
    props.live,
  );
  if (!d) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const max = Math.max(1, ...d.keys.map((k) => k.distinct));
  // A phone scrolls the wide table of a metric sideways in its card.
  return (
    <div class="card flush" {...scrollRegion(`Attributes of ${d.name}`)}>
      <div class="head">
        <h2>
          <span class="mono">{d.name}</span> · {count(d.series, d.series_capped)} series · last seen{" "}
          {ago(d.last_seen)}
        </h2>
      </div>
      <table>
        <thead>
          <tr>
            <th>Attribute</th>
            <th class="w-160">Distinct values</th>
            <th>Top values (data points)</th>
          </tr>
        </thead>
        <tbody>
          {d.keys.map((k) => (
            <AttrRow key={String(k.resource) + k.key} k={k} max={max} limit={props.limit} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Cardinality(props: { live: boolean }): JSX.Element {
  const [ov, err, reload] = usePoll(() => api<CardOverview>("/cardinality"), [], 5000, props.live);
  const [limits] = usePoll(() => api<Limits>("/limits"), [], 5000, false);
  const [open, setOpen] = useState<string | null>(null);
  const [q, setQ] = useState("");
  const [resetErr, attempt] = useAttempt();
  if (!ov) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const shown = ov.metrics.filter((m) => m.name.includes(q));
  const reset = async (): Promise<void> => {
    await api("/cardinality", { method: "DELETE" });
    setOpen(null);
    reload();
  };
  return (
    <div class="stack">
      <div class="card flush">
        <div class="head">
          <h2>
            Series per metric · counting since {fmtTime(ov.since)}
            {ov.dropped > 0 && ` · ${fmtNum(ov.dropped)} points of untracked metrics`}
          </h2>
          <div class="head-tools">
            <input
              placeholder="Filter metrics"
              value={q}
              onInput={(e) => {
                setQ(inputValue(e));
              }}
            />
          </div>
          <HeadAction
            icon="reset"
            label="Reset"
            title={onMain() ? "Hide the metrics last seen before now, on Main only" : undefined}
            onClick={() => {
              attempt(reset);
            }}
          />
        </div>
        <ErrorBanner text={resetErr} />
        {ov.reset_at && (
          <div class="hint pad">
            Reset on Main at {fmtTime(ov.reset_at)}: the metrics last seen before are hidden.
          </div>
        )}
        <MetricTable metrics={shown} open={open} setOpen={setOpen} />
      </div>
      {open && (
        <MetricDetail name={open} live={props.live} limit={limits?.max_attribute_values ?? 0} />
      )}
    </div>
  );
}
