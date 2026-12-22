// Helpers of the Cluster page.
import type { Instance } from "../lib/clusterTypes";
import { ago, fmtTime } from "../lib/format";

export const PAGE_SIZE = 50;

// STATUS_POLL is the shortest refresh of the Cluster page: the default
// heartbeat (shared_storage.status_interval). Main reads the registry at
// most this often, so a faster poll shows nothing new.
export const STATUS_POLL = 10_000;

// healthState is the pill class of a health: green, yellow or red.
export function healthState(h: string): string {
  return h === "up" ? "ok" : h === "stale" ? "warn" : "error";
}

// stateNote tells that the state of a stale or offline boot can be old.
export function stateNote(i: Instance): string | null {
  if (i.health === "stale") {
    return `No heartbeat for ${ago(i.updated)}: this state can be old.`;
  }
  if (i.health === "offline") {
    return i.state === "stopped"
      ? "The process stopped."
      : `No heartbeat since ${fmtTime(i.updated)}.`;
  }
  return null;
}

// instancesQuery is the query of a page of instances.
export function instancesQuery(
  role: string,
  health: string,
  current: boolean,
  offset: number,
): string {
  const q = new URLSearchParams({ offset: String(offset), limit: String(PAGE_SIZE) });
  if (role) {
    q.set("role", role);
  }
  if (health) {
    q.set("health", health);
  }
  if (current) {
    q.set("current", "true");
  }
  return "/cluster/instances?" + q.toString();
}

/** Refresh is how a part of the Cluster page polls: each `every` ms while `live`. */
export interface Refresh {
  live: boolean;
  every: number;
}
