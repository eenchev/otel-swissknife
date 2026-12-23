// The search row of the item list: the search, the Filters menu, the
// time range and the list state.
import type { ComponentChildren, JSX } from "preact";

import { FilterMenu } from "../components/popover";
import { TimeRange } from "../components/timeRange";
import { Check } from "../components/ui";
import { fmtCount, fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { ItemQuery } from "../lib/itemFeed";
import type { Signal } from "../lib/types";
import { StatusSelect } from "./requests";

// NAME_LABEL is the item name of each signal, for the name filter.
const NAME_LABEL: Record<Signal, string> = {
  traces: "Span name",
  metrics: "Metric name",
  logs: "Log body",
  profiles: "Sample type",
};

// filterCount counts the set filters of the Filters menu.
export function filterCount(f: ItemQuery): number {
  return [f.traceId, f.status, f.errorsOnly, f.service, f.name].filter(Boolean).length;
}

// Toolbar shows the search and a Filters menu with the less used filters.
// TextFilter is an exact-match filter field of the Filters menu.
function TextFilter(props: {
  label: string;
  value: string;
  set: (v: string) => void;
}): JSX.Element {
  return (
    <label class="field">
      {props.label}
      <input
        value={props.value}
        onInput={(e) => {
          props.set(inputValue(e).trim());
        }}
      />
    </label>
  );
}

function ClearFilters({ set }: { set: (p: Partial<ItemQuery>) => void }): JSX.Element {
  return (
    <button
      class="ghost"
      onClick={() => {
        set({ traceId: "", status: "", errorsOnly: false, service: "", name: "" });
      }}
    >
      Clear filters
    </button>
  );
}

function Toolbar(props: {
  signal: Signal;
  f: ItemQuery;
  set: (p: Partial<ItemQuery>) => void;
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
        class="grow"
        onInput={(e) => {
          set({ q: inputValue(e) });
        }}
      />
      <FilterMenu count={filterCount(f)}>
        <TextFilter
          label="Service"
          value={f.service}
          set={(service) => {
            set({ service });
          }}
        />
        <TextFilter
          label={NAME_LABEL[signal]}
          value={f.name}
          set={(name) => {
            set({ name });
          }}
        />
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
        {filterCount(f) > 0 && <ClearFilters set={set} />}
      </FilterMenu>
      {props.children}
    </div>
  );
}

// ListHead is the search of the list: the search, the Filters menu and the
// time range, then the children (the list state).
export function ListHead(props: {
  signal: Signal;
  f: ItemQuery;
  set: (p: Partial<ItemQuery>) => void;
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

// ListState shows the counts and the rate of the list and the auto-refresh switch.
export function ListState(props: {
  shown: number;
  total?: number;
  rate: number;
  /** gated is set while the feed is too fast to list. */
  gated?: boolean;
  follow: boolean;
  setFollow: (on: boolean) => void;
  paused: boolean;
}): JSX.Element {
  return (
    <div class="inline">
      <span class="hint">
        {props.total === undefined
          ? ""
          : props.gated
            ? `${props.total.toLocaleString()} kept`
            : `${props.shown.toLocaleString()} of ${fmtCount(props.total, "item")}`}
        {props.rate > 0 && ` · ${fmtNum(props.rate, props.rate < 10 ? 1 : 0)}/s`}
      </span>
      <Check checked={props.follow} onChange={props.setFollow}>
        auto-refresh
      </Check>
      {/* After the switch, so the switch does not move when it shows. */}
      {props.paused && <span class="hint">paused while the pointer is on the list</span>}
    </div>
  );
}

/** FilterChips shows the set filters of the Filters menu, each with a ✕ to remove it. */
export function FilterChips(props: {
  signal: Signal;
  f: ItemQuery;
  set: (p: Partial<ItemQuery>) => void;
}): JSX.Element | null {
  const { f, set } = props;
  const chips: [string, string, Partial<ItemQuery>][] = [];
  const add = (label: string, value: string, clear: Partial<ItemQuery>): void => {
    if (value) {
      chips.push([label, value, clear]);
    }
  };
  add("service", f.service, { service: "" });
  add(NAME_LABEL[props.signal].toLowerCase(), f.name, { name: "" });
  add("trace", f.traceId, { traceId: "" });
  add("backend", f.status, { status: "" });
  add("errors only", f.errorsOnly ? "yes" : "", { errorsOnly: false });
  if (chips.length === 0) {
    return null;
  }
  return (
    <div class="filter-chips">
      {chips.map(([label, value, clear]) => (
        <button
          key={label}
          class="filter-chip"
          aria-label={`Remove the filter ${label} ${value}`}
          onClick={() => {
            set(clear);
          }}
        >
          <span class="dim">{label}</span> {value} <span aria-hidden="true">✕</span>
        </button>
      ))}
    </div>
  );
}
