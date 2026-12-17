// The item browser of a capture: search, a table and the selected item.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { useDetailWidth } from "../components/resizer";
import { Check, ErrorBanner, Pill } from "../components/ui";
import { api } from "../lib/api";
import { fmtTime } from "../lib/format";
import { rowKey } from "../lib/keys";
import { hashQuery, inputValue, replaceQuery, useDebounced, usePoll } from "../lib/hooks";
import type { CaptureInfo, CapturedItem, ItemPage, Signal } from "../lib/types";
import { type Column, backend, columnsOf } from "./itemColumns";
import { ItemDetail } from "./itemDetail";
import { SelectionBar } from "./itemSelection";
import { StatusSelect } from "./requests";

interface Query {
  q: string;
  status: string;
  errorsOnly: boolean;
  traceId: string;
}

function itemsPath(id: string, f: Query): string {
  const p = new URLSearchParams({ limit: "200" });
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
  return `/captures/${id}/items?${p.toString()}`;
}

function ItemRow(props: {
  r: CapturedItem;
  cols: readonly Column[];
  selected: boolean;
  picked: boolean;
  onOpen: (r: CapturedItem) => void;
  onPick: (seqs: number[], on: boolean) => void;
}): JSX.Element {
  const { r } = props;
  const [state, text] = backend(r);
  return (
    <tr
      class={props.selected ? "clickable selected" : "clickable"}
      tabIndex={0}
      aria-selected={props.selected}
      onClick={() => {
        props.onOpen(r);
      }}
      onKeyDown={(e) => {
        rowKey(e, () => {
          props.onOpen(r);
        });
      }}
    >
      <td
        class="pick"
        onClick={(e) => {
          e.stopPropagation();
        }}
      >
        <input
          type="checkbox"
          aria-label="Select"
          checked={props.picked}
          onChange={(e) => {
            props.onPick([r.seq], (e.target as HTMLInputElement).checked);
          }}
        />
      </td>
      <td class="mono">{fmtTime(r.captured)}</td>
      <td class="small trunc">{r.service ?? "–"}</td>
      {props.cols.map(([l, f]) => {
        const v = f(r);
        return (
          <td
            key={l}
            class={l === "Attributes" ? "small trunc attrs" : "small trunc"}
            title={v}
            style={r.error ? { color: "var(--bad)" } : undefined}
          >
            {v}
          </td>
        );
      })}
      <td>
        <Pill state={state}>{text}</Pill>
      </td>
    </tr>
  );
}

function ItemTable(props: {
  items: CapturedItem[];
  signal: Signal;
  sel: number | undefined;
  onOpen: (r: CapturedItem) => void;
  picked: Set<number>;
  onPick: (seqs: number[], on: boolean) => void;
  // onHover lets the list stay still while the pointer is on it, so that
  // a click opens the row that the user sees.
  onHover: (inside: boolean) => void;
}): JSX.Element {
  const cols = columnsOf(props.signal);
  return (
    <div
      class="table-wrap"
      onMouseEnter={() => {
        props.onHover(true);
      }}
      onMouseLeave={() => {
        props.onHover(false);
      }}
    >
      <table>
        <thead>
          <tr>
            <th class="pick">
              <input
                type="checkbox"
                aria-label="Select all shown"
                checked={
                  props.items.length > 0 && props.items.every((r) => props.picked.has(r.seq))
                }
                onChange={(e) => {
                  props.onPick(
                    props.items.map((r) => r.seq),
                    (e.target as HTMLInputElement).checked,
                  );
                }}
              />
            </th>
            <th>Received</th>
            <th>Service</th>
            {cols.map(([l]) => (
              <th key={l}>{l}</th>
            ))}
            <th>Backend</th>
          </tr>
        </thead>
        <tbody>
          {props.items.map((r) => (
            <ItemRow
              key={r.seq}
              r={r}
              cols={cols}
              selected={props.sel === r.seq}
              picked={props.picked.has(r.seq)}
              onOpen={props.onOpen}
              onPick={props.onPick}
            />
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Toolbar(props: {
  signal: Signal;
  f: Query;
  set: (p: Partial<Query>) => void;
}): JSX.Element {
  const { signal, f, set } = props;
  return (
    <div class="inline">
      <input
        type="search"
        placeholder="Search text in items…"
        value={f.q}
        style={{ width: "240px" }}
        onInput={(e) => {
          set({ q: inputValue(e) });
        }}
      />
      {signal !== "metrics" && (
        <input
          placeholder="trace id"
          class="mono"
          value={f.traceId}
          style={{ width: "150px" }}
          onInput={(e) => {
            set({ traceId: inputValue(e).trim() });
          }}
        />
      )}
      <StatusSelect
        value={f.status}
        any="Any backend answer"
        onChange={(status) => {
          set({ status });
        }}
      />
      {signal !== "metrics" && (
        <Check
          checked={f.errorsOnly}
          onChange={(errorsOnly) => {
            set({ errorsOnly });
          }}
        >
          errors only
        </Check>
      )}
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
}): JSX.Element {
  return (
    <div class="card detail">
      {props.sel ? (
        <ItemDetail r={props.sel} capture={props.capture} onTrace={props.onTrace} />
      ) : (
        <div class="empty">
          Select an item to see its attributes, resource, request and what each backend answered.
        </div>
      )}
    </div>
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
      item,
    });
  }, [f.q, f.status, f.errorsOnly, f.traceId, item]);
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
    [capture.id, q, f.status, f.errorsOnly, f.traceId],
    2000,
    live && follow,
  );
  const set = (p: Partial<Query>): void => {
    setF({ ...f, ...p });
  };
  const [frozen, setFrozen] = useState<CapturedItem[] | null>(null);
  const items = frozen ?? page?.items ?? [];
  const sel = open ? (items.find((r) => r.seq === open.seq) ?? open) : null;
  useShareable(query, sel, pending);
  const [picked, pick, clearPicked] = usePicked();
  const [split, handle] = useDetailWidth();
  return (
    <div class="split" style={split}>
      <div class="card flush">
        <div class="head">
          <Toolbar signal={signal} f={f} set={set} />
          <div class="inline">
            <span class="hint">
              {page ? `${String(items.length)} shown of ${String(page.total)} kept` : ""}
              {frozen ? " · paused while the pointer is on the list" : ""}
            </span>
            <Check checked={follow} onChange={setFollow}>
              auto-refresh
            </Check>
          </div>
        </div>
        <SelectionBar capture={capture} items={items} picked={picked} clear={clearPicked} />
        <ErrorBanner text={err} />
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
        {page?.next_before ? (
          <div class="hint" style={{ padding: "10px 16px" }}>
            Showing the newest 200. Narrow the search to see older items.
          </div>
        ) : null}
      </div>
      {handle}
      <DetailCard
        sel={sel}
        capture={capture}
        onTrace={(traceId) => {
          set({ traceId });
        }}
      />
    </div>
  );
}
