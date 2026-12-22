// What the boxes of the cluster diagram say (pages/clusterDiagram.tsx).
import type { Instance } from "./clusterTypes";
import type { Group } from "./clusterLayout";
import { ago, fmtNum } from "./format";

/** GROUP_MAX is the most boxes of a group; the Instances tab lists all. */
export const GROUP_MAX: Record<Group, number> = { main: 4, ingestor: 10, analyzer: 10 };

/** Tone "gone" is a process that stopped normally: no failure. */
export type Tone = "ok" | "warn" | "bad" | "gone" | "none";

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
  /** late has no heartbeat for some time, and gone does not run any more. */
  late: boolean;
  gone: boolean;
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
  const last = Math.max(...mains.filter((i) => !standby(i) && !isGone(i)).map(epoch));
  const role = (i: Instance): string => {
    if (standby(i)) {
      return "standby";
    }
    return epoch(i) === last && !isGone(i) ? "leader" : "former leader";
  };
  return new Map(mains.map((i) => [keyOf(i), role(i)]));
}

const isGone = (i: Instance): boolean => i.health === "offline";
const isStopped = (i: Instance): boolean => isGone(i) && i.state === "stopped";

function toneOf(i: Instance): Tone {
  if (isStopped(i)) {
    return "gone";
  }
  if (i.health !== "up") {
    return i.health === "stale" ? "warn" : "bad";
  }
  return i.state === "degraded" ? "warn" : "ok";
}

function statOf(i: Instance, rate: number | null | undefined, role: string | undefined): string {
  if (i.role === "main" || isGone(i)) {
    return role ?? (i.app_version ? `version ${i.app_version}` : "");
  }
  const perSec = rate === null || rate === undefined ? "" : `${fmtNum(rate)} events/s`;
  if (i.role === "ingestor") {
    return perSec || "no rate yet";
  }
  const n = i.details?.analyzer?.leases?.length ?? 0;
  return [perSec, `${String(n)} partition${n === 1 ? "" : "s"}`].filter(Boolean).join(" · ");
}

function nodeOf(
  i: Instance,
  group: Group,
  rate: number | null | undefined,
  role: string | undefined,
): ClusterNode {
  const word = isStopped(i) || (i.health === "up" && i.state !== "ready") ? i.state : i.health;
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
    late: i.health !== "up",
    gone: isGone(i),
    tip: `${group} ${i.instance_id}: ${stat}, ${word}, last heartbeat ${ago(i.updated)}`,
  };
}

const NAMES: Record<Group, string> = { main: "Main", ingestor: "ingestor", analyzer: "analyzer" };

// note is a box or a line of text that stands for no process.
function note(group: Group, kind: "none" | "more", title: string): ClusterNode {
  const id = `${kind}:${group}`;
  return {
    id,
    group,
    kind,
    title,
    stat: "",
    status: "",
    tone: "none",
    idle: false,
    late: false,
    gone: false,
    tip: title,
  };
}

/**
 * groupNodes are the boxes of one group: the leader first, then the other
 * running processes, then those that went away less than showGone (ns) ago.
 * When there are too many, the running ones with a problem are drawn first.
 */
export function groupNodes(
  list: Instance[],
  group: Group,
  rates: Map<string, number | null>,
  showGone: number,
): ClusterNode[] {
  const all = list.filter((i) => i.role === group && (!isGone(i) || i.age_ns <= showGone));
  const roles = group === "main" ? mainRoles(all) : new Map<string, string>();
  const nodes = all.map((i) => nodeOf(i, group, rates.get(keyOf(i)), roles.get(keyOf(i))));
  const max = GROUP_MAX[group];
  const rank = (n: ClusterNode): number => {
    if (n.gone) {
      return n.tone === "gone" ? 3 : 2;
    }
    return nodes.length > max && n.tone === "ok" ? 1 : 0;
  };
  const shown = nodes
    .toSorted((a, b) => rank(a) - rank(b) || Number(a.idle) - Number(b.idle))
    .slice(0, max);
  if (!nodes.some((n) => !n.gone)) {
    shown.unshift(note(group, "none", `No ${NAMES[group]} is running`));
  }
  const more = nodes.length - Math.min(nodes.length, max);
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
