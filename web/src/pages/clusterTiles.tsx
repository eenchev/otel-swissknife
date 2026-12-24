// The summary tiles of a distributed setup: the processes of each role by
// health, the leased partitions and the pending events.
import type { JSX } from "preact";

import type { ClusterSummary } from "../lib/clusterTypes";
import { fmtNum } from "../lib/format";

const ROLES: [string, string][] = [
  ["main", "Main"],
  ["ingestor", "Ingestors"],
  ["analyzer", "Analyzers"],
];

// roleSub tells the processes that are not up: "1 stale · 2 offline".
export function roleSub(c: Record<string, number>): string {
  const total = Object.values(c).reduce((a, b) => a + b, 0);
  if (total === 0) {
    return "none";
  }
  const other = ["stale", "offline", "stopped"]
    .filter((h) => c[h])
    .map((h) => `${String(c[h])} ${h}`);
  return other.length ? other.join(" · ") : "all up";
}

export function ClusterTiles({ s }: { s: ClusterSummary }): JSX.Element {
  return (
    <div class="tiles">
      {ROLES.map(([r, label]) => {
        const c = s.instances?.[r] ?? {};
        const sub = roleSub(c);
        const tone = c.offline ? "sub text-bad" : c.stale ? "sub text-warn" : "sub";
        return (
          <div key={r} class="tile">
            <div class="label">{label}</div>
            <div class="value">{fmtNum(c.up ?? 0, 0)} up</div>
            <div class={tone}>{sub}</div>
          </div>
        );
      })}
      <div class="tile">
        <div class="label">Partitions</div>
        <div class="value">
          {s.leased_partitions}/{s.partitions}
        </div>
        <div class={s.leased_partitions < s.partitions ? "sub text-bad" : "sub"}>
          {s.leased_partitions < s.partitions ? "some without an analyzer" : "all leased"}
        </div>
      </div>
      <div class="tile">
        <div class="label">Pending events</div>
        <div class="value">{fmtNum(s.pending_events, 0)}</div>
        <div class="sub">{s.kafka_topic ? "in Kafka" : "in the archive"}, not processed</div>
      </div>
    </div>
  );
}
