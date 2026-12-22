// The live feed of the item list: server-sent rows when it can, else a
// poll of the rows. See docs/item-feed.md.
import { useEffect, useState } from "preact/hooks";

import { fromTime, toTime } from "./timeRange";
import { api } from "./api";
import { usePoll } from "./hooks";
import { parseExact } from "./json";
import type { ItemRow, RowPage, StreamMsg } from "./types";

/** ItemQuery is the search of the item list. */
export interface ItemQuery {
  q: string;
  status: string;
  errorsOnly: boolean;
  traceId: string;
  service: string;
  name: string;
  // from and to are time range values (lib/timeRange.ts); empty is no limit.
  from: string;
  to: string;
}

/** queryKey names a capture and a query, to start again when one changes. */
export function queryKey(capture: string, f: ItemQuery): string {
  return [
    capture,
    f.q,
    f.status,
    String(f.errorsOnly),
    f.traceId,
    f.service,
    f.name,
    f.from,
    f.to,
  ].join("|");
}

/** MAX_LIVE is the most rows that the list keeps while it follows the feed. */
export const MAX_LIVE = 2000;

/** STREAM_WAIT is how long the list waits for the first stream message, in ms. */
export const STREAM_WAIT = 5000;

/** PAGE is the size of one page of rows. */
export const PAGE = 200;

/** queryParams are the filters of a query as URL parameters. */
export function queryParams(f: ItemQuery, extra: Record<string, string> = {}): URLSearchParams {
  const p = new URLSearchParams(extra);
  const set = (k: string, v: string | undefined): void => {
    if (v) {
      p.set(k, v);
    }
  };
  set("q", f.q);
  set("status", f.status);
  set("errors", f.errorsOnly ? "1" : "");
  set("trace_id", f.traceId);
  set("service", f.service);
  set("name", f.name);
  set("from", fromTime(f.from));
  set("to", toTime(f.to));
  return p;
}

/** rowsPath is the rows request of a query, below seq `before` when set. */
export function rowsPath(capture: string, f: ItemQuery, before = 0): string {
  const extra: Record<string, string> = { limit: String(PAGE) };
  if (before) {
    extra.before = String(before);
  }
  return `/captures/${encodeURIComponent(capture)}/rows?${queryParams(f, extra).toString()}`;
}

/** LiveFeed is what the list shows of the feed. */
export interface LiveFeed {
  rows: ItemRow[];
  /** nextBefore is the seq to ask older rows below (0 = none). */
  nextBefore: number;
  total?: number;
  rate: number;
  rateLimit: number;
  notes: string[];
  /** rawHorizon is the capture time before which the items expired. */
  rawHorizon?: string;
  /** fast is set when the query's items come in faster than the limit. */
  fast: boolean;
  loaded: boolean;
}

const EMPTY: LiveFeed = {
  rows: [],
  nextBefore: 0,
  rate: 0,
  rateLimit: 0,
  notes: [],
  fast: false,
  loaded: false,
};

/** isFast reports whether a rate is above a limit (0 = no limit). */
export function isFast(rate: number, limit: number): boolean {
  return limit > 0 && rate > limit;
}

/** applyMsg adds a stream message to the feed. */
export function applyMsg(prev: LiveFeed, m: StreamMsg, cap = MAX_LIVE): LiveFeed {
  const items = m.items ?? [];
  let rows = m.reset || m.fast ? items : [...items, ...prev.rows];
  const updates = new Map((m.updates ?? []).map((u) => [u.seq, u.status]));
  if (updates.size > 0) {
    rows = rows.map((r) => {
      const status = updates.get(r.seq);
      return status === undefined ? r : { ...r, status };
    });
  }
  let nextBefore = m.reset ? (m.next_before ?? 0) : prev.nextBefore;
  if (rows.length > cap) {
    rows = rows.slice(0, cap);
    nextBefore = rows.at(-1)?.seq ?? 0;
  }
  return {
    rows: m.fast ? [] : rows,
    nextBefore,
    total: m.total,
    rate: m.rate,
    rateLimit: m.rate_limit,
    notes: m.notes ?? [],
    rawHorizon: m.raw_horizon,
    fast: m.fast,
    loaded: true,
  };
}

/** fromPage is the feed of a page of rows. */
export function fromPage(p: RowPage, timeBound: boolean): LiveFeed {
  return {
    rows: p.items ?? [],
    nextBefore: p.next_before ?? 0,
    total: p.total,
    rate: p.rate,
    rateLimit: p.rate_limit,
    notes: p.notes ?? [],
    rawHorizon: p.raw_horizon,
    fast: !timeBound && isFast(p.rate, p.rate_limit),
    loaded: true,
  };
}

// noStream is set once a stream failed before its first message (for
// example the recorded demo has none): the page polls from then on.
let noStream = typeof EventSource === "undefined";

/** resetStreamSupport forgets a failed stream (for the tests). */
export function resetStreamSupport(on: boolean): void {
  noStream = !on;
}

/**
 * useItemFeed follows the rows of a query. While `follow` is on and the
 * query has no end time, it reads the item stream; else, or when the
 * stream does not work, it polls the rows every 2 s (once when not
 * following). A change of the capture or the query starts again.
 */
export function useItemFeed(
  capture: string,
  f: ItemQuery,
  follow: boolean,
): { feed: LiveFeed; err: string | null } {
  const key = queryKey(capture, f);
  const [broken, setBroken] = useState(noStream);
  const streaming = follow && !f.to && !broken;
  const [feed, setFeed] = useState<{ key: string; feed: LiveFeed }>({ key, feed: EMPTY });
  useEffect(() => {
    if (!streaming) {
      return undefined;
    }
    const url = `/api/v1/captures/${encodeURIComponent(capture)}/stream?${queryParams(f, { limit: String(PAGE) }).toString()}`;
    const es = new EventSource(url);
    let got = false;
    es.addEventListener("rows", (e) => {
      got = true;
      const m = parseExact((e as MessageEvent<string>).data) as StreamMsg;
      setFeed((prev) => ({ key, feed: applyMsg(prev.key === key ? prev.feed : EMPTY, m) }));
    });
    const fail = (): void => {
      if (!got) {
        noStream = true;
        es.close();
        setBroken(true);
      }
      // After a first message, EventSource connects again by itself, and
      // the first message of the new stream resets the list.
    };
    es.onerror = fail;
    // A proxy in front of the UI can hold the events back: with no first
    // message after STREAM_WAIT, poll.
    const timer = setTimeout(fail, STREAM_WAIT);
    return () => {
      clearTimeout(timer);
      es.close();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- key holds the query
  }, [key, streaming]);
  const [page, err] = usePoll(
    () => (streaming ? Promise.resolve(null) : api<RowPage>(rowsPath(capture, f))),
    [key, streaming],
    2000,
    follow && !streaming,
  );
  if (!streaming) {
    return { feed: page ? fromPage(page, f.to !== "") : EMPTY, err };
  }
  return { feed: feed.key === key ? feed.feed : EMPTY, err: null };
}
