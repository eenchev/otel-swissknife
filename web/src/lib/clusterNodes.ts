// What the boxes of the cluster diagram say (pages/clusterDiagram.tsx).
import type { Instance } from "./clusterTypes";
import type { Group } from "./clusterLayout";
import { ago, fmtNum } from "./format";

/** GROUP_MAX is the most boxes of a group; the Instances tab lists all. */
export const GROUP_MAX: Record<Group, number> = { main: 4, ingestor: 10, analyzer: 10 };

export type Tone = "ok" | "warn" | "bad" | "none";

export interface ClusterNode {
  id: string;
  group: Group;
  /** kind "none" says that the group has no process, "more" how many are not drawn. */
  kind: "instance" | "none" | "more";
  title: string;
  /** stat is the second line, and status the third. */
  stat: string;
  status: string;
  tone: Tone;
  /** idle is a Main that does not lead: a standby or a former leader. */
  idle: boolean;
  tip: string;
}

export const keyOf = (i: Instance): string => i.instance_id + "/" + i.boot_id;

/**
 * mainRoles tells the leader, the standbys and the former leaders by key, or
 * nothing without leader election. A leader that crashed says for some
 * heartbeats that it leads: the highest epoch is the real one.
 */
export function mainRoles(mains: Instance[]): Map<string, string> {
  const epoch = (i: Instance): number => i.details?.main?.leader_epoch ?? 0;
  const standby = (i: Instance): boolean => i.details?.main?.standby === true;
  if (!mains.some((i) => standby(i) || epoch(i) > 0)) {
    return new Map();
  }
  const last = Math.max(...mains.filter((i) => !standby(i)).map(epoch));
  const role = (i: Instance): string => {
    if (standby(i)) {
      return "standby";
    }
    return epoch(i) === last ? "leader" : "former leader";
  };
  return new Map(mains.map((i) => [keyOf(i), role(i)]));
}

function toneOf(i: Instance): Tone {
  if (i.health !== "up") {
    return i.health === "stale" ? "warn" : "bad";
  }
  return i.state === "degraded" ? "warn" : "ok";
}

function statOf(i: Instance, rate: number | null | undefined, role: string | undefined): string {
  const perSec = rate === null || rate === undefined ? "" : `${fmtNum(rate)} events/s`;
  const a = i.details?.analyzer;
  if (i.role === "analyzer") {
    const n = a?.leases?.length ?? 0;
    return [perSec, `${String(n)} partition${n === 1 ? "" : "s"}`].filter(Boolean).join(" · ");
  }
  if (i.role === "ingestor") {
    return perSec || "no rate yet";
  }
  if (role) {
    return role;
  }
  return i.app_version ? `version ${i.app_version}` : "UI and API";
}

function nodeOf(
  i: Instance,
  group: Group,
  rate: number | null | undefined,
  role: string | undefined,
): ClusterNode {
  const word = i.health === "up" && i.state !== "ready" ? i.state : i.health;
  const stat = statOf(i, rate, role);
  const status = `${word} · ${ago(i.updated)}`;
  return {
    id: keyOf(i),
    group,
    kind: "instance",
    title: i.instance_id,
    stat,
    status,
    tone: toneOf(i),
    idle: !!role && role !== "leader",
    tip: `${group} ${i.instance_id}: ${stat}, ${word}, last heartbeat ${ago(i.updated)}`,
  };
}

const NAMES: Record<Group, string> = { main: "Main", ingestor: "ingestor", analyzer: "analyzer" };

// note is a box or a line of text that stands for no process.
function note(group: Group, kind: "none" | "more", title: string): ClusterNode {
  const id = `${kind}:${group}`;
  return { id, group, kind, title, stat: "", status: "", tone: "none", idle: false, tip: title };
}

/**
 * groupNodes are the boxes of one group. A process that stopped normally is
 * not drawn; one that went away without a stop is. The leader is the first
 * Main. When there are too many, the ones with a problem are drawn first.
 */
export function groupNodes(
  list: Instance[],
  group: Group,
  rates: Map<string, number | null>,
): ClusterNode[] {
  const all = list.filter(
    (i) => i.role === group && !(i.health === "offline" && i.state === "stopped"),
  );
  if (all.length === 0) {
    return [note(group, "none", `No ${NAMES[group]} is running`)];
  }
  const roles = group === "main" ? mainRoles(all) : new Map<string, string>();
  const max = GROUP_MAX[group];
  let shown = all.map((i) => nodeOf(i, group, rates.get(keyOf(i)), roles.get(keyOf(i))));
  if (shown.length > max) {
    shown = shown.toSorted((a, b) => Number(a.tone === "ok") - Number(b.tone === "ok"));
  }
  shown = shown.toSorted((a, b) => Number(a.idle) - Number(b.idle)).slice(0, max);
  const more = all.length - shown.length;
  return more > 0 ? [...shown, note(group, "more", `${String(more)} more`)] : shown;
}

/** shorten cuts the middle of a name: the end of a pod name tells the pods apart. */
export function shorten(s: string, max: number): string {
  if (s.length <= max) {
    return s;
  }
  const end = Math.floor((max - 1) / 2);
  return s.slice(0, max - 1 - end) + "…" + s.slice(s.length - end);
}
