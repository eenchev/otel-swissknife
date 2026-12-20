// The item list of a feed that is too fast to list live: the rate, the
// largest groups of recent items (a click filters by one) and a snapshot.
import type { JSX } from "preact";

import { scrollRegion } from "../components/ui";
import { api } from "../lib/api";
import { fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import { rowKey } from "../lib/keys";
import { type ItemQuery, queryParams } from "../lib/itemFeed";
import type { ItemGroup, ItemGroups } from "../lib/types";

/** SNAPSHOT_MAX is how many times the limit still allows a snapshot. */
export const SNAPSHOT_MAX = 10;

function groupsPath(capture: string, f: ItemQuery): string {
  const p = queryParams({ ...f, from: "", to: "" }, { limit: "12" });
  return `/captures/${encodeURIComponent(capture)}/groups?${p.toString()}`;
}

// errorShare is the percent of a group's items flagged as error.
function errorShare(g: ItemGroup): string {
  return g.count > 0 && g.errors > 0
    ? `${String(Math.max(1, Math.round((g.errors / g.count) * 100)))}%`
    : "–";
}

function GroupRow(props: {
  g: ItemGroup;
  rate: number;
  pick: (g: ItemGroup) => void;
}): JSX.Element {
  const { g } = props;
  const share = props.rate > 0 ? Math.min(100, Math.round((g.rate / props.rate) * 100)) : 0;
  return (
    <tr
      class="clickable"
      tabIndex={0}
      onClick={() => {
        props.pick(g);
      }}
      onKeyDown={(e) => {
        rowKey(e, () => {
          props.pick(g);
        });
      }}
    >
      <td class="small trunc">{g.service || "–"}</td>
      <td class="small trunc">{g.name || "–"}</td>
      <td class={g.errors > 0 ? "num text-bad" : "num"}>{errorShare(g)}</td>
      <td class="num">{fmtNum(g.rate, 1)}</td>
      <td class="num hide-narrow">{share}%</td>
    </tr>
  );
}

/**
 * FastFeed shows why the list does not follow the feed, and the ways to
 * see items: a filter (pick a group) or, when not far too fast, a
 * snapshot of the newest items.
 */
export function FastFeed(props: {
  capture: string;
  f: ItemQuery;
  rate: number;
  limit: number;
  live: boolean;
  pick: (g: ItemGroup) => void;
  onSnapshot: () => void;
}): JSX.Element {
  const { rate, limit } = props;
  const path = groupsPath(props.capture, props.f);
  const [groups] = usePoll(() => api<ItemGroups>(path), [path], 5000, props.live);
  const list = groups?.groups ?? [];
  const snapshot = rate <= limit * SNAPSHOT_MAX;
  return (
    <div class="fast-feed">
      <div class="banner">
        <b>{fmtNum(rate, 0)} items/s</b> match. That is too fast to list live (the limit is{" "}
        {fmtNum(limit, 0)}
        /s). The counts and charts still count every item. Pick a group below to filter, or add a
        filter above.
      </div>
      <div class="inline">
        {snapshot ? (
          <button onClick={props.onSnapshot}>Show a snapshot</button>
        ) : (
          <span class="hint">Over {SNAPSHOT_MAX}× the limit: add a filter to see items.</span>
        )}
      </div>
      <h2 class="fast-title">Largest groups in the last minute</h2>
      {list.length === 0 ? (
        <div class="empty">{groups ? "No items in the last minute." : "Loading the groups…"}</div>
      ) : (
        <div class="table-wrap" {...scrollRegion("Largest item groups")}>
          <table class="groups">
            <thead>
              <tr>
                <th>Service</th>
                <th>Name</th>
                <th class="num">Errors</th>
                <th class="num">Items/s</th>
                <th class="num hide-narrow">Share</th>
              </tr>
            </thead>
            <tbody>
              {list.map((g) => (
                <GroupRow
                  key={`${g.service}|${g.name}`}
                  g={g}
                  rate={groups?.rate ?? rate}
                  pick={props.pick}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
      {groups && groups.more > 0 && (
        <div class="hint">{groups.more} smaller groups are not shown.</div>
      )}
    </div>
  );
}

/** SnapshotBar is the bar above a snapshot of a fast feed. */
export function SnapshotBar(props: {
  at: string;
  rate: number;
  refresh: () => void;
  close: () => void;
}): JSX.Element {
  return (
    <div class="inline snapshot-bar">
      <span class="hint">
        Snapshot at {props.at} · {fmtNum(props.rate, 0)} items/s come in
      </span>
      <button onClick={props.refresh}>Refresh</button>
      <button class="ghost" onClick={props.close}>
        Back to the groups
      </button>
    </div>
  );
}
