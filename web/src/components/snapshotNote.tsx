// SnapshotNote tells, on Main, which committed findings snapshots the
// findings come from (docs/analyzer.md#durable-findings): their time, and
// the partitions whose findings are stale, missing or bad. A missing
// partition has no findings: it does not count as zero.
import type { JSX } from "preact";

import { api } from "../lib/api";
import type { components } from "../lib/api.gen";
import { onMain } from "../lib/features";
import { ago } from "../lib/format";
import { MAIN_POLL, usePoll } from "../lib/hooks";
import { Banner } from "./ui";

export type FindingList = components["schemas"]["api.findingList"];
export type FindingPartition = components["schemas"]["findstore.Partition"];

const problems: Record<string, string> = {
  stale: "stale: events wait and the analyzer makes no progress on them",
  missing: "missing: the snapshot or the storage cannot be read",
  bad: "bad: the snapshot or its commit record cannot be decoded",
};

// LOSS_SHOWN is how long the note tells a loss of findings.
const LOSS_SHOWN = 24 * 3600 * 1000;

function lostLately(p: FindingPartition, now = Date.now()): boolean {
  return !!p.lost && now - Date.parse(p.lost.time) < LOSS_SHOWN;
}

/** SnapshotNote is nothing outside Main. It polls each `every` ms while `live`. */
export function SnapshotNote({
  live = true,
  every = 2 * MAIN_POLL,
}: {
  live?: boolean;
  every?: number;
}): JSX.Element | null {
  const main = onMain();
  const [list] = usePoll(
    () => (main ? api<FindingList>("/cluster/findings") : Promise.resolve(null)),
    [main],
    every,
    main && live,
  );
  if (!main || !list) {
    return null;
  }
  return <SnapshotSummary parts={list.partitions ?? []} />;
}

/** SnapshotSummary shows the time of the snapshots and the partitions with a problem. */
export function SnapshotSummary(props: {
  parts: readonly FindingPartition[];
  now?: number;
}): JSX.Element {
  const withData = props.parts.filter((p) => p.state === "ok" || p.state === "stale");
  const oldest = withData
    .map((p) => p.committed)
    .filter((t): t is string => !!t)
    .sort()[0];
  const bad = props.parts.filter((p) => p.state in problems);
  const lost = props.parts.filter((p) => lostLately(p, props.now));
  return (
    <>
      <div class="hint pad">
        {withData.length === 0
          ? "No committed findings yet: the analyzers commit them at each checkpoint."
          : `From the committed snapshots of ${String(withData.length)} of ${String(props.parts.length)} partitions; the oldest is from ${ago(oldest, props.now)}.`}
      </div>
      {bad.length > 0 && (
        <Banner>
          {bad.map((p) => (
            <div key={p.partition}>
              Partition {p.partition} is {problems[p.state]}
              {p.committed ? ` (last commit ${ago(p.committed, props.now)})` : ""}.
            </div>
          ))}
        </Banner>
      )}
      {lost.length > 0 && (
        <Banner>
          {lost.map((p) => (
            <div key={p.partition}>
              Partition {p.partition} lost its findings {ago(p.lost?.time, props.now)} and started
              empty: {p.lost?.reason}
            </div>
          ))}
        </Banner>
      )}
    </>
  );
}
