// The item browser of a capture: search, a table and the selected item.
import type { ComponentChildren, JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { useDetailWidth } from "../components/resizer";
import { DetailPane } from "../components/detailPane";
import { FilterMenu } from "../components/popover";
import { fromTime, TimeRange, toTime } from "../components/timeRange";
import { Check, ErrorBanner } from "../components/ui";
import { api } from "../lib/api";
import { hashQuery, inputValue, replaceQuery, useDebounced, usePoll } from "../lib/hooks";
import type { CaptureInfo, CapturedItem, ItemPage, Signal } from "../lib/types";
import { ItemDetail } from "./itemDetail";
import { ItemTable } from "./itemTable";
import { SelectionBar } from "./itemSelection";
import { StatusSelect } from "./requests";

interface Query {
  q: string;
  status: string;
  errorsOnly: boolean;
  traceId: string;
  // from and to are time range values (lib/timeRange.ts); empty is no limit.
  from: string;
  to: string;
}

function itemsPath(id: string, f: Query, before = 0): string {
  const p = new URLSearchParams({ limit: "200" });
  if (before) {
    p.set("before", String(before));
  }
  if (f.q) {
    p.set("q", f.q);
  }
  if (f.status) {
    p.set("status", f.status);
  }
  if (f.errorsOnly) {
    p.set("errors", "1");
  }
  if (f.traceId) {
    p.set("trace_id", f.traceId);
  }
  const from = fromTime(f.from);
  if (from) {
    p.set("from", from);
  }
  const to = toTime(f.to);
  if (to) {
    p.set("to", to);
  }
  return `/captures/${id}/items?${p.toString()}`;
}

// filterCount counts the set filters of the Filters menu.
export function filterCount(f: Query): number {
  return [f.traceId, f.status, f.errorsOnly].filter(Boolean).length;
}

// Toolbar shows the search and a Filters menu with the less used filters.
function Toolbar(props: {
  signal: Signal;
  f: Query;
  set: (p: Partial<Query>) => void;
  children: ComponentChildren; // the time range
}): JSX.Element {
  const { signal, f, set } = props;
  return (
    <div class="inline item-toolbar">
      <input
        type="search"
        aria-label="Search text in items"
        placeholder="Search text in items…"
        value={f.q}
        style={{ flex: "1 1 160px", minWidth: "120px" }}
        onInput={(e) => {
          set({ q: inputValue(e) });
        }}
      />
      <FilterMenu count={filterCount(f)}>
        {signal !== "metrics" && (
          <label class="field">
            Trace id
            <input
              class="mono"
              value={f.traceId}
              onInput={(e) => {
                set({ traceId: inputValue(e).trim() });
              }}
            />
          </label>
        )}
        <label class="field">
          Backend answer
          <StatusSelect
            value={f.status}
            any="Any backend answer"
            onChange={(status) => {
              set({ status });
            }}
          />
        </label>
        {(signal === "traces" || signal === "logs") && (
          <Check
            checked={f.errorsOnly}
            onChange={(errorsOnly) => {
              set({ errorsOnly });
            }}
          >
            errors only
          </Check>
        )}
        {filterCount(f) > 0 && (
          <button
            class="ghost"
            onClick={() => {
              set({ traceId: "", status: "", errorsOnly: false });
            }}
          >
            Clear filters
          </button>
        )}
      </FilterMenu>
      {props.children}
    </div>
  );
}

// ListHead is the search of the list: the search, the Filters menu and the
// time range, then the children (the list state).
function ListHead(props: {
  signal: Signal;
  f: Query;
  set: (p: Partial<Query>) => void;
  children: ComponentChildren;
}): JSX.Element {
  const { f, set } = props;
  return (
    <div class="head item-head">
      <Toolbar signal={props.signal} f={f} set={set}>
        <TimeRange
          value={{ from: f.from, to: f.to }}
          onChange={(r) => {
            set(r);
          }}
        />
      </Toolbar>
      {props.children}
    </div>
  );
}

// ListState shows the counts of the list and the auto-refresh switch.
function ListState(props: {
  shown: number;
  total?: number;
  follow: boolean;
  setFollow: (on: boolean) => void;
  paused: boolean;
}): JSX.Element {
  return (
    <div class="inline">
      <span class="hint">
        {props.total === undefined
          ? ""
          : `${String(props.shown)} shown of ${String(props.total)} kept`}
      </span>
      <Check checked={props.follow} onChange={props.setFollow}>
        auto-refresh
      </Check>
      {/* After the checkbox, so the checkbox does not move when it shows. */}
      {props.paused && <span class="hint">paused while the pointer is on the list</span>}
    </div>
  );
}

function emptyText(c: CaptureInfo): string {
  return c.matched || c.buffered
    ? "Nothing matches the search."
    : "Nothing captured yet. Items that pass the filter show up here.";
}

function DetailCard(props: {
  sel: CapturedItem | null;
  capture: CaptureInfo;
  onTrace: (traceId: string) => void;
  onClose: () => void;
}): JSX.Element {
  return (
    <DetailPane open={props.sel !== null} onClose={props.onClose} label="Item detail">
      {props.sel ? (
        <ItemDetail r={props.sel} capture={props.capture} onTrace={props.onTrace} />
      ) : (
        <div class="empty">
          Select an item to see its attributes, resource, request and what each backend answered.
        </div>
      )}
    </DetailPane>
  );
}

// fromURL is the search of a shared link, or an empty search.
function fromURL(trace?: string): Query {
  const p = hashQuery();
  return {
    q: p.get("q") ?? "",
    status: p.get("status") ?? "",
    errorsOnly: p.get("errors") === "1",
    traceId: trace ?? "",
    from: p.get("from") ?? "",
    to: p.get("to") ?? "",
  };
}

// useShareable keeps the search and the open item in the URL, so that the
// URL is a link to this exact item.
function useShareable(f: Query, sel: CapturedItem | null, pending: boolean): void {
  // While the shared item loads, the URL keeps it.
  const item = sel ? String(sel.seq) : pending ? hashQuery().get("item") : null;
  useEffect(() => {
    replaceQuery({
      q: f.q,
      status: f.status,
      errors: f.errorsOnly ? "1" : null,
      trace: f.traceId,
      from: f.from,
      to: f.to,
      item,
    });
  }, [f.q, f.status, f.errorsOnly, f.traceId, f.from, f.to, item]);
}

/**
 * useSharedItem opens the item of a shared link (?item=<seq>). It loads the
 * item from the capture, so it opens also when it is not on the first page.
 * It returns true while the item loads.
 */
function useSharedItem(capture: string, open: (r: CapturedItem) => void): boolean {
  const [seq] = useState(() => Number(hashQuery().get("item")) || 0);
  const [pending, setPending] = useState(seq > 0);
  useEffect(() => {
    if (!seq) {
      return;
    }
    api<CapturedItem>(`/captures/${encodeURIComponent(capture)}/items/${String(seq)}`).then(
      (r) => {
        open(r);
        setPending(false);
      },
      () => {
        setPending(false);
      },
    );
    // Only the first capture: a later switch is not a shared link.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return pending;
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
    <div class="inline" style={{ padding: "10px 16px" }}>
      <button class="ghost" disabled={older.busy} onClick={older.more}>
        Load 200 older items
      </button>
      <span class="hint">{props.shown} shown</span>
      {older.err && (
        <span class="hint" role="alert" style={{ color: "var(--bad)" }}>
          Could not load older items: {older.err}
        </span>
      )}
    </div>
  );
}

/**
 * useOlder adds older pages of items to the newest page, which the poll
 * keeps current. A new capture or search starts again from the newest page.
 */
export function useOlder(
  capture: string,
  f: Query,
  page: ItemPage | null,
): { items: CapturedItem[]; next: number; busy: boolean; err: string; more: () => void } {
  const key = [capture, f.q, f.status, f.errorsOnly, f.traceId, f.from, f.to].join("|");
  const [state, setState] = useState<{ key: string; items: CapturedItem[]; next: number }>({
    key,
    items: [],
    next: 0,
  });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const cur = state.key === key ? state : { key, items: [], next: 0 };
  const newest = page?.items ?? [];
  const last = newest.at(-1)?.seq ?? Infinity;
  const items = [...newest, ...cur.items.filter((r) => r.seq < last)];
  const next = cur.items.length ? cur.next : (page?.next_before ?? 0);
  const more = (): void => {
    setBusy(true);
    setErr("");
    void api<ItemPage>(itemsPath(capture, f, next))
      .then(
        (p) => {
          setState({ key, items: [...cur.items, ...p.items], next: p.next_before ?? 0 });
        },
        (e: unknown) => {
          setErr(e instanceof Error ? e.message : String(e));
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

export function ItemBrowser(props: {
  capture: CaptureInfo;
  signal: Signal;
  trace?: string;
  live: boolean;
  source?: ComponentChildren; // the capture picker row
}): JSX.Element {
  const { capture, signal, live } = props;
  const [f, setF] = useState<Query>(() => fromURL(props.trace));
  const [open, setOpen] = useState<CapturedItem | null>(null);
  // The item of a shared link, loaded from the capture.
  const pending = useSharedItem(capture.id, setOpen);
  const [follow, setFollow] = useState(true);
  const q = useDebounced(f.q, 300);
  const query = { ...f, q };
  const [page, err] = usePoll(
    () => api<ItemPage>(itemsPath(capture.id, query)),
    [capture.id, q, f.status, f.errorsOnly, f.traceId, f.from, f.to],
    2000,
    live && follow,
  );
  const set = (p: Partial<Query>): void => {
    setF({ ...f, ...p });
  };
  const [frozen, setFrozen] = useState<CapturedItem[] | null>(null);
  const older = useOlder(capture.id, query, page);
  const items = frozen ?? older.items;
  const sel = open ? (items.find((r) => r.seq === open.seq) ?? open) : null;
  useShareable(query, sel, pending);
  const [picked, pick, clearPicked] = usePicked();
  const [split, handle] = useDetailWidth();
  return (
    <div class="split" style={split}>
      <div class="card flush">
        {props.source}
        <ListHead signal={signal} f={f} set={set}>
          <ListState
            shown={items.length}
            total={page?.total}
            follow={follow}
            setFollow={setFollow}
            paused={frozen !== null}
          />
        </ListHead>
        <SelectionBar capture={capture} items={items} picked={picked} clear={clearPicked} />
        <ErrorBanner text={err} />
        {/* A fixed height, so the page does not move when a search finds less. */}
        <div class="item-list">
          {items.length === 0 ? (
            <div class="empty">{emptyText(capture)}</div>
          ) : (
            <ItemTable
              items={items}
              signal={signal}
              sel={sel?.seq}
              onOpen={setOpen}
              picked={picked}
              onPick={pick}
              onHover={(inside) => {
                setFrozen(inside && follow ? items : null);
              }}
            />
          )}
        </div>
        <OlderButton older={older} shown={items.length} />
      </div>
      {handle}
      <DetailCard
        sel={sel}
        capture={capture}
        onTrace={(traceId) => {
          set({ traceId });
        }}
        onClose={() => {
          setOpen(null);
        }}
      />
    </div>
  );
}
