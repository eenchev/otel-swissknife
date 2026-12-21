// The failed share of the sends of a signal, in total and per destination.

import type { JSX } from "preact";

import { fmtNum } from "../lib/format";
import type { DestFailed } from "../lib/types";

const pctOf = (failed: number, items: number): number | null =>
  items ? (Math.min(failed, items) / items) * 100 : null;

/**
 * failedPct is the share of the sends that failed: the items that the
 * destinations failed of all items sent to them. Each destination counts its
 * own sends, so the total is never over 100%.
 */
export function failedPct(dests: DestFailed[]): number | null {
  let items = 0;
  let failed = 0;
  for (const d of dests) {
    items += d.items;
    failed += Math.min(d.failed, d.items);
  }
  return pctOf(failed, items);
}

export const fmtPct = (v: number | null): string => (v === null ? "–" : fmtNum(v, 2) + "%");

// FailedStat is the total failed share, with one line for each destination.
export function FailedStat({ dests }: { dests: DestFailed[] }): JSX.Element {
  return (
    <div class="stat">
      <div class="label">failed %</div>
      <div class="value">{fmtPct(failedPct(dests))}</div>
      <div class="sub">{dests.length ? "of sends, all destinations" : "nothing sent"}</div>
      {dests.length > 1 && (
        <ul class="dest-failed" aria-label="failed % per destination">
          {dests.map((d) => (
            <li key={d.name} title={`${fmtNum(d.failed)} of ${fmtNum(d.items)} items failed`}>
              <span class="trunc">{d.name}</span>
              <span class={d.failed ? "bad" : ""}>{fmtPct(pctOf(d.failed, d.items))}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
