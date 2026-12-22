// The optional features that are on in the config file. The UI shows the
// pages and views of a feature only when it is on.
import { api } from "./api";
import { MAIN_POLL, setPollFloor, usePoll } from "./hooks";
import type { OpAMPAgents, OpAMPClient } from "./opampTypes";
import type { Overview } from "./types";

export interface Features {
  arrow: boolean;
  opamp: boolean;
  // self is the page about SwissKnife itself: Cluster on Main, else Health.
  // It is null until the role is known.
  self: SelfPage | null;
}

export type SelfPage = "health" | "cluster";

export const ALL_ON: Features = { arrow: true, opamp: true, self: null };

export function featuresOf(ov: Overview | null, op: OpAMPAgents | null): Features {
  if (!ov || !op) {
    return ALL_ON;
  }
  const arrowRx = ov.receivers.some((r) => r.kind === "arrow" && Boolean(r.config.listen));
  const arrowDest = ov.destinations.some((d) => d.config.type === "arrow");
  return {
    arrow: arrowRx || arrowDest,
    opamp: op.enabled,
    self: ov.role === "main" ? "cluster" : "health",
  };
}

let mainRole = false;

/**
 * onMain tells if the UI is the one of Main (the main role). Main receives
 * nothing: its views of traffic show the ingestors and analyzers, and its
 * pipeline is the one of an ingestor.
 */
export function onMain(): boolean {
  return mainRole;
}

/** setMain sets the role of the UI; App sets it from the overview, tests directly. */
export function setMain(on: boolean): void {
  mainRole = on;
  setPollFloor(on ? MAIN_POLL : 0);
}

/** useFeatures reads the features now and every 30 seconds. Until it knows, all are on. */
export function useFeatures(): Features {
  const [ov] = usePoll(() => api<Overview>("/stats/overview"), [], 30000);
  const [op] = usePoll(() => api<OpAMPAgents>("/opamp/agents"), [], 30000);
  if (ov) {
    setMain(ov.role === "main");
  }
  return featuresOf(ov, op);
}

/** useManagedSections reads the sections of the config that an OpAMP server manages. */
export function useManagedSections(): readonly string[] {
  const [client] = usePoll(() => api<OpAMPClient>("/opamp/client"), [], 10000);
  return client?.managed ?? [];
}

let ingestor = "";

/** setPipelineIngestor selects the ingestor whose pipeline Main shows ("" is the first). */
export function setPipelineIngestor(id: string): void {
  ingestor = id;
}

/** pipelineIngestor is the ingestor whose pipeline Main shows. */
export function pipelineIngestor(): string {
  return ingestor;
}

/** ofIngestor adds the selected ingestor to a pipeline path on Main. */
export function ofIngestor(path: string): string {
  return mainRole && ingestor ? `${path}?instance=${encodeURIComponent(ingestor)}` : path;
}

/** runPath is the path of a replay or a load run. On Main it names the ingestor, because each ingestor numbers its own runs. */
export function runPath(
  kind: "loads" | "replays",
  run: { id: string; ingestor?: string },
  action = "",
): string {
  const path = `/${kind}/${run.id}${action}`;
  return run.ingestor ? `${path}?instance=${encodeURIComponent(run.ingestor)}` : path;
}
