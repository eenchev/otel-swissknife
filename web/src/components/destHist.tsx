// Opt-in latency, payload and batch-size histograms of the destinations.
import type { JSX } from "preact";

import { scrollRegion } from "./ui";

import { fmtBytes, fmtMs, fmtNum } from "../lib/format";
import type { DestStatus, Histogram } from "../lib/types";

type Fmt = (v: number) => string;

const ROWS: [keyof NonNullable<DestStatus["histograms"]>, string, Fmt][] = [
  ["latency_seconds", "Send latency", (v) => fmtMs(v * 1000)],
  ["payload_bytes", "Payload size", (v) => fmtBytes(v)],
  ["batch_items", "Items per request", (v) => fmtNum(Math.round(v))],
];

// Bars draws the share of each bucket; the title gives its range.
function Bars({ h, fmt }: { h: Histogram; fmt: Fmt }): JSX.Element {
  const max = Math.max(1, ...h.counts);
  return (
    <span class="bars">
      {h.counts.map((c, i) => {
        const upper =
          i < h.bounds.length ? "≤ " + fmt(h.bounds[i] ?? 0) : "> " + fmt(h.bounds.at(-1) ?? 0);
        return (
          <i
            key={i}
            title={`${upper}: ${fmtNum(c)}`}
            style={{ height: `${String(Math.round((c / max) * 100))}%` }}
          />
        );
      })}
    </span>
  );
}

function DestRows({ d }: { d: DestStatus }): JSX.Element[] {
  const hs = d.histograms;
  if (!hs) {
    return [];
  }
  return ROWS.map(([k, label, fmt], i) => {
    const h = hs[k];
    return (
      <tr key={k}>
        <td>{i === 0 ? d.config.name : ""}</td>
        <td>{label}</td>
        <td class="num">{h.count ? fmt(h.p50) : "–"}</td>
        <td class="num">{h.count ? fmt(h.p95) : "–"}</td>
        <td class="num">{h.count ? fmt(h.p99) : "–"}</td>
        <td class="num">{fmtNum(h.count)}</td>
        <td>
          <Bars h={h} fmt={fmt} />
        </td>
      </tr>
    );
  });
}

export function DestHistTable({ dests }: { dests: DestStatus[] }): JSX.Element | null {
  const withHists = dests.filter((d) => d.histograms);
  if (withHists.length === 0) {
    return null;
  }
  return (
    <div class="card flush" {...scrollRegion("Latency, payload and batch size")}>
      <div class="head">
        <h2>Latency, payload and batch size · estimated percentiles</h2>
      </div>
      <table class="dest-hist">
        <thead>
          <tr>
            <th>Destination</th>
            <th>Measure</th>
            <th class="num">p50</th>
            <th class="num">p95</th>
            <th class="num">p99</th>
            <th class="num">Count</th>
            <th>Distribution</th>
          </tr>
        </thead>
        <tbody>{withHists.flatMap((d) => DestRows({ d }))}</tbody>
      </table>
    </div>
  );
}
