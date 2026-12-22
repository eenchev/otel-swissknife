// The health of SwissKnife itself: the process, or the distributed setup on
// Main. The pages of the OTLP data show nothing about it, so a dot on the
// Health or Cluster tab tells that something there needs a look.
import { api } from "./api";
import type { components } from "./api.gen";
import type { ClusterSummary } from "./clusterTypes";
import type { SelfPage } from "./features";
import { usePoll } from "./hooks";

type Schemas = components["schemas"];

export type ProcessHealth = Schemas["api.healthAnswer"];
export type StorageInfo = Schemas["api.storageAnswer"];
type FindingList = Schemas["api.findingList"];

const POLL = 30000;

/** clusterNeedsLook is true when a process, a partition or its findings have a problem. */
export function clusterNeedsLook(s: ClusterSummary | null, f: FindingList | null): boolean {
  const down = Object.values(s?.instances ?? {}).some(
    (c) => (c?.stale ?? 0) + (c?.offline ?? 0) > 0,
  );
  const free = !!s && s.leased_partitions < s.partitions;
  const findings = (f?.partitions ?? []).some((p) => ["stale", "missing", "bad"].includes(p.state));
  return down || free || !!s?.errors?.length || !!s?.warnings?.length || findings;
}

/** processNeedsLook is true when the process is not ready, or did not inspect all requests. */
export function processNeedsLook(h: ProcessHealth | null): boolean {
  return !!h && (!h.ready || h.inspection.dropped > 0);
}

/** useNeedsLook tells if the Health or the Cluster page has a problem to show. */
export function useNeedsLook(page: SelfPage): boolean {
  const on = (want: SelfPage, path: string) => () =>
    page === want ? api<unknown>(path) : Promise.resolve(null);
  const [h] = usePoll(on("health", "/health"), [page], POLL, page === "health");
  const [s] = usePoll(on("cluster", "/cluster"), [page], POLL, page === "cluster");
  const [f] = usePoll(on("cluster", "/cluster/findings"), [page], POLL, page === "cluster");
  return page === "cluster"
    ? clusterNeedsLook(s as ClusterSummary | null, f as FindingList | null)
    : processNeedsLook(h as ProcessHealth | null);
}
