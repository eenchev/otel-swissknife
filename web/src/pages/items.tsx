// The item browser of a capture: search, a table of short rows and the
// selected item. The rows follow the live feed (lib/itemFeed.ts); a feed
// that is too fast shows its largest groups instead (fastFeed.tsx).
import type { ComponentChildren, JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { useDetailWidth } from "../components/resizer";
import { DetailPane } from "../components/detailPane";
import { timeText } from "../components/chart";
import { ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import { fmtTime } from "../lib/format";
import { hashQuery, replaceQuery, useDebounced, usePoll } from "../lib/hooks";
import {
  type ItemQuery,
  type LiveFeed,
  PAGE,
  queryKey,
  rowsPath,
  useItemFeed,
  MAX_LIVE,
} from "../lib/itemFeed";
import type { CaptureInfo, CapturedItem, ItemRow, RowPage, Signal } from "../lib/types";
import { FastFeed, SnapshotBar } from "./fastFeed";
import { ItemDetail } from "./itemDetail";
import { SelectionBar } from "./itemSelection";
import { ItemTable } from "./itemTable";
import { FilterChips, ListHead, ListState } from "./itemToolbar";

export { filterCount } from "./itemToolbar";

function emptyText(c: CaptureInfo): string {
  return c.matched || c.buffered
    ? "Nothing matches the search."
    : "Nothing captured yet. Items that pass the filter show up here.";
}

/**
 * useItem loads the whole item of the selected row. While the item waits
 * for the backend answer, it loads it again every 2 s.
 */
function useItem(
  capture: string,
  seq: number,
  live: boolean,
): [CapturedItem | null, string | null] {
  const [pending, setPending] = useState(false);
  const [item, err] = usePoll(
    () =>
      seq
        ? api<CapturedItem>(`/captures/${encodeURIComponent(capture)}/items/${String(seq)}`)
        : Promise.resolve(null),
    [capture, seq],
    2000,
    live && pending,
  );
  const now = item?.seq === seq && item.request?.status === "pending";
  useEffect(() => {
    setPending(now);
  }, [now]);
  return [item?.seq === seq ? item : null, err];
}

function DetailCard(props: {
  seq: number;
  capture: CaptureInfo;
  live: boolean;
  onTrace: (traceId: string) => void;
  onClose: () => void;
}): JSX.Element {
  const [item, err] = useItem(props.capture.id, props.seq, props.live);
  let body: ComponentChildren;
  if (!props.seq) {
    body = (
      <div class="empty">
        Select an item to see its attributes, resource, request and what each backend answered.
      </div>
    );
  } else if (item) {
    body = <ItemDetail r={item} capture={props.capture} onTrace={props.onTrace} />;
  } else if (err) {
    body = <div class="empty">This item is not in the capture any more: {err}</div>;
  } else {
    body = <Loading />;
  }
  return (
    <DetailPane open={props.seq > 0} onClose={props.onClose} label="Item detail">
      {body}
    </DetailPane>
  );
}

// fromURL is the search of a shared link, or an empty search.
function fromURL(trace?: string): ItemQuery {
  const p = hashQuery();
  return {
    q: p.get("q") ?? "",
    status: p.get("status") ?? "",
    errorsOnly: p.get("errors") === "1",
    traceId: trace ?? "",
    service: p.get("service") ?? "",
    name: p.get("name") ?? "",
    from: p.get("from") ?? "",
    to: p.get("to") ?? "",
  };
}

// useShareable keeps the search and the open item in the URL, so that the
// URL is a link to this exact item.
function useShareable(f: ItemQuery, seq: number): void {
  useEffect(() => {
    replaceQuery({
      q: f.q,
      status: f.status,
      errors: f.errorsOnly ? "1" : null,
      trace: f.traceId,
      service: f.service,
      name: f.name,
      from: f.from,
      to: f.to,
      item: seq ? String(seq) : null,
    });
  }, [f.q, f.status, f.errorsOnly, f.traceId, f.service, f.name, f.from, f.to, seq]);
}

function OlderButton(props: {
  older: ReturnType<typeof useOlder>;
  shown: number;
}): JSX.Element | null {
  const { older } = props;
  if (!older.next) {
    return null;
  }
  return (
    <div class="inline pad-wide">
      <button class="ghost" disabled={older.busy} aria-busy={older.busy} onClick={older.more}>
        Load {PAGE} older items
      </button>
      <span class="hint">{props.shown} shown</span>
      {older.err && (
        <span class="hint text-bad" role="alert">
          Could not load older items: {older.err}
        </span>
      )}
    </div>
  );
}

// ListEnd is the button for older items, or the note that they expired.
function ListEnd(props: {
  older: ReturnType<typeof useOlder>;
  items: ItemRow[];
  horizon?: string;
}): JSX.Element {
  const { older, items } = props;
  return older.next ? (
    <OlderButton older={older} shown={items.length} />
  ) : (
    <ExpiredNote horizon={props.horizon} oldest={items.at(-1)?.captured} />
  );
}

// EXPIRED_NEAR_MS: the oldest item is this close to the raw horizon.
const EXPIRED_NEAR_MS = 5 * 60_000;

/**
 * ExpiredNote tells, at the end of the list, that older items expired: the
 * raw retention dropped them, and only the stats history keeps their counts.
 */
export function ExpiredNote(props: { horizon?: string; oldest?: string }): JSX.Element | null {
  const h = props.horizon ? Date.parse(props.horizon) : NaN;
  const oldest = props.oldest ? Date.parse(props.oldest) : NaN;
  // Only when the list ends near the horizon: else the capture size, not
  // the retention, is why the list ends.
  if (Number.isNaN(h) || Number.isNaN(oldest) || oldest - h > EXPIRED_NEAR_MS) {
    return null;
  }
  return (
    <p class="hint pad-wide m-0">
      Items captured before {timeText(Math.floor(h / 1000), 1)} expired (raw retention). The rate
      chart keeps their stats: choose a longer time range.
    </p>
  );
}

// OlderRows are the older pages of a query; from is the seq they start below.
interface OlderRows {
  key: string;
  items: ItemRow[];
  next: number;
  from: number;
}

/**
 * useOlder adds older pages of rows below the newest rows, which the feed
 * keeps current. A new capture or search starts again from the newest rows.
 */
export function useOlder(
  capture: string,
  f: ItemQuery,
  newest: ItemRow[],
  nextBefore: number,
): { items: ItemRow[]; next: number; busy: boolean; err: string; more: () => void } {
  const key = queryKey(capture, f);
  const [state, setState] = useState<OlderRows>({ key, items: [], next: 0, from: 0 });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  // The feed keeps MAX_LIVE rows and drops the oldest ones: there is then a
  // gap above the older pages, thus they start again below the newest rows.
  const gap = newest.length >= MAX_LIVE && nextBefore > state.from;
  const cur = state.key === key && !gap ? state : { key, items: [], next: 0, from: nextBefore };
  const last = newest.at(-1)?.seq ?? Infinity;
  const items = [...newest, ...cur.items.filter((r) => r.seq < last)];
  const next = cur.items.length ? cur.next : nextBefore;
  const more = (): void => {
    setBusy(true);
    setErr("");
    void api<RowPage>(rowsPath(capture, f, next))
      .then(
        (p) => {
          setState({
            key,
            items: [...cur.items, ...(p.items ?? [])],
            next: p.next_before ?? 0,
            from: cur.items.length ? cur.from : next,
          });
        },
        (e: unknown) => {
          setErr(message(e));
        },
      )
      .finally(() => {
        setBusy(false);
      });
  };
  return { items, next, busy, err, more };
}

// usePicked holds the items picked with the checkboxes, by seq.
function usePicked(): [Set<number>, (seqs: number[], on: boolean) => void, () => void] {
  const [picked, setPicked] = useState<Set<number>>(new Set());
  const pick = (seqs: number[], on: boolean): void => {
    const next = new Set(picked);
    seqs.forEach((q) => (on ? next.add(q) : next.delete(q)));
    setPicked(next);
  };
  return [
    picked,
    pick,
    () => {
      setPicked(new Set());
    },
  ];
}

/**
 * useSnapshot is a still page of the newest rows of a fast feed, taken on
 * demand. A new capture or search drops it.
 */
function useSnapshot(
  capture: string,
  f: ItemQuery,
): { page: RowPage | null; at: string; take: () => void; drop: () => void; err: string } {
  const key = queryKey(capture, f);
  const [snap, setSnap] = useState<{ key: string; page: RowPage; at: string } | null>(null);
  const [err, setErr] = useState("");
  const take = (): void => {
    setErr("");
    api<RowPage>(rowsPath(capture, f)).then(
      (page) => {
        setSnap({ key, page, at: fmtTime(new Date().toISOString()) });
      },
      (e: unknown) => {
        setErr(message(e));
      },
    );
  };
  const cur = snap?.key === key ? snap : null;
  return {
    page: cur?.page ?? null,
    at: cur?.at ?? "",
    take,
    drop: () => {
      setSnap(null);
    },
    err,
  };
}

/** ListBody is the list part of the browser: the table, or the groups of a fast feed. */
function ListBody(props: {
  capture: CaptureInfo;
  signal: Signal;
  f: ItemQuery;
  feed: LiveFeed;
  gated: boolean;
  live: boolean;
  follow: boolean;
  items: ItemRow[];
  seq: number;
  set: (p: Partial<ItemQuery>) => void;
  open: (seq: number) => void;
  snapshot: () => void;
  picked: Set<number>;
  pick: (seqs: number[], on: boolean) => void;
  freeze: (rows: ItemRow[] | null) => void;
}): JSX.Element {
  const { feed, items } = props;
  if (props.gated) {
    return (
      <FastFeed
        capture={props.capture.id}
        f={props.f}
        rate={feed.rate}
        limit={feed.rateLimit}
        live={props.live}
        pick={(g) => {
          props.set({ service: g.service, name: g.name });
        }}
        onSnapshot={props.snapshot}
      />
    );
  }
  if (items.length === 0) {
    return <div class="empty">{feed.loaded ? emptyText(props.capture) : "Loading items…"}</div>;
  }
  return (
    <ItemTable
      items={items}
      signal={props.signal}
      sel={props.seq || undefined}
      onOpen={(r) => {
        props.open(r.seq);
      }}
      picked={props.picked}
      onPick={props.pick}
      onHover={(inside) => {
        props.freeze(inside && props.follow ? items : null);
      }}
    />
  );
}

/**
 * useList is the rows that the list shows: the feed (or a snapshot of a
 * fast feed), the older pages below, or the still rows while the pointer
 * is on the list.
 */
function useList(capture: string, f: ItemQuery, feed: LiveFeed) {
  const snap = useSnapshot(capture, f);
  const [frozen, setFrozen] = useState<ItemRow[] | null>(null);
  const still = feed.fast && snap.page !== null;
  const shown = still ? (snap.page?.items ?? []) : feed.rows;
  const older = useOlder(capture, f, shown, still ? 0 : feed.nextBefore);
  return {
    snap,
    older,
    items: frozen ?? older.items,
    frozen: frozen !== null,
    setFrozen,
    gated: feed.fast && !still,
  };
}

export function ItemBrowser(props: {
  capture: CaptureInfo;
  signal: Signal;
  trace?: string;
  live: boolean;
  source?: ComponentChildren; // the capture picker row
}): JSX.Element {
  const { capture, signal, live } = props;
  const [f, setF] = useState<ItemQuery>(() => fromURL(props.trace));
  const [seq, setSeq] = useState(() => Number(hashQuery().get("item")) || 0);
  const [follow, setFollow] = useState(true);
  const q = useDebounced(f.q, 300);
  const query = { ...f, q };
  const { feed, err } = useItemFeed(capture.id, query, live && follow);
  const set = (p: Partial<ItemQuery>): void => {
    setF({ ...f, ...p });
  };
  const list = useList(capture.id, query, feed);
  const { snap, older, items, gated } = list;
  useShareable(query, seq);
  const [picked, pick, clearPicked] = usePicked();
  const [split, handle] = useDetailWidth();
  return (
    <div class="split" style={split}>
      <div class="card flush">
        {props.source}
        <ListHead signal={signal} f={f} set={set}>
          <ListState
            shown={items.length}
            gated={gated}
            total={feed.loaded ? feed.total : undefined}
            rate={feed.rate}
            follow={follow}
            setFollow={setFollow}
            paused={list.frozen}
          />
          <FilterChips signal={signal} f={f} set={set} />
        </ListHead>
        <SelectionBar capture={capture} picked={picked} clear={clearPicked} />
        <ErrorBanner text={err ?? snap.err} />
        {snap.page && feed.fast && (
          <SnapshotBar at={snap.at} rate={feed.rate} refresh={snap.take} close={snap.drop} />
        )}
        {/* A fixed height, so the page does not move when a search finds less. */}
        <div class="item-list">
          <ListBody
            capture={capture}
            signal={signal}
            f={query}
            feed={feed}
            gated={gated}
            live={live}
            follow={follow}
            items={items}
            seq={seq}
            set={set}
            open={setSeq}
            snapshot={snap.take}
            picked={picked}
            pick={pick}
            freeze={list.setFrozen}
          />
        </div>
        {!gated && <ListEnd older={older} items={items} horizon={feed.rawHorizon} />}
      </div>
      {handle}
      <DetailCard
        seq={seq}
        capture={capture}
        live={live}
        onTrace={(traceId) => {
          set({ traceId });
        }}
        onClose={() => {
          setSeq(0);
        }}
      />
    </div>
  );
}
