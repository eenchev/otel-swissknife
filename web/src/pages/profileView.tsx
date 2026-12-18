// The view of profiles, as in the Grafana profiles explorer: the top
// functions table, the flame graph, both side by side, or the sandwich of
// one function (its callers above, its callees below). Click a function in
// the table or the graph to choose it.
import type { JSX } from "preact";
import { useMemo, useState } from "preact/hooks";

import { FlameGraph, type Highlight } from "../components/flameGraph";
import { scrollRegion, Seg } from "../components/ui";
import { type FlameNode, type FunctionRow, functions, sandwich } from "../lib/flame";
import { fmtBytes, fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";

// fmtValue writes a sample value in its unit (from type/unit).
export function fmtValue(v: number, sampleType: string): string {
  const unit = sampleType.split("/")[1] ?? "";
  if (unit === "bytes") {
    return fmtBytes(v);
  }
  if (unit === "nanoseconds") {
    return v >= 1e9 ? `${(v / 1e9).toFixed(2)} s` : `${(v / 1e6).toFixed(1)} ms`;
  }
  return fmtNum(v);
}

export type Mode = "table" | "flame" | "both" | "sandwich";

const MODES: readonly (readonly [Mode, string])[] = [
  ["table", "Top table"],
  ["flame", "Flame graph"],
  ["both", "Both"],
  ["sandwich", "Sandwich"],
];

// TABLE_ROWS is the most rows of the top table.
const TABLE_ROWS = 200;

function pct(v: number, sum: number): string {
  return sum > 0 ? `${((100 * v) / sum).toFixed(1)}%` : "–";
}

function TopTable(props: {
  rows: FunctionRow[];
  sum: number;
  fmt: (v: number) => string;
  fn: string;
  onPick: (name: string) => void;
  // compact leaves out the % columns, for the table beside the graph.
  compact?: boolean;
}): JSX.Element {
  const { rows, sum, fmt, fn, compact } = props;
  return (
    <div class="table-wrap">
      <table class="fn-table">
        <thead>
          <tr>
            <th>Function</th>
            <th class="num">Self</th>
            {!compact && <th class="num">Self %</th>}
            <th class="num">Total</th>
            {!compact && <th class="num">Total %</th>}
          </tr>
        </thead>
        <tbody>
          {rows.slice(0, TABLE_ROWS).map((f) => (
            <tr
              key={f.name}
              class={"clickable" + (f.name === fn ? " selected" : "")}
              onClick={() => {
                props.onPick(f.name);
              }}
            >
              <td class="bar-cell trunc mono" title={f.name}>
                <div
                  class="bar"
                  style={{ width: `${String(sum > 0 ? (100 * f.self) / sum : 0)}%` }}
                />
                <span>{f.name}</span>
              </td>
              <td class="num">{fmt(f.self)}</td>
              {!compact && <td class="num">{pct(f.self, sum)}</td>}
              <td class="num">{fmt(f.total)}</td>
              {!compact && <td class="num">{pct(f.total, sum)}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// filterRows keeps the functions that match the search.
function filterRows(rows: FunctionRow[], search: string): FunctionRow[] {
  const q = search.toLowerCase();
  return q === "" ? rows : rows.filter((r) => r.name.toLowerCase().includes(q));
}

function SandwichView(props: {
  root: FlameNode;
  fn: string;
  // picked is false when fn is the top function, not a chosen one.
  picked: boolean;
  fmt: (v: number) => string;
}): JSX.Element {
  const { root, fn, fmt } = props;
  if (fn === "") {
    return (
      <div class="empty">
        Click a function in the table or the graph to see its callers and callees.
      </div>
    );
  }
  const s = sandwich(root, fn);
  const none: Highlight = { search: "", fn: "" };
  return (
    <div class="stack">
      <span class="hint">
        Callers of {fn}
        {props.picked
          ? ""
          : " (the top function: click a function in Top table or Flame graph to choose another)"}
      </span>
      <FlameGraph root={s.callers} fmt={fmt} highlight={none} invert />
      <span class="hint">Callees of {fn}</span>
      <FlameGraph root={s.callees} fmt={fmt} highlight={none} />
    </div>
  );
}

export function ProfileView(props: {
  root: FlameNode;
  sampleType: string;
  initial?: Mode;
}): JSX.Element {
  const { root, sampleType } = props;
  const [mode, setMode] = useState<Mode>(props.initial ?? "both");
  const [search, setSearch] = useState("");
  const [fn, setFn] = useState("");
  const fmt = (v: number): string => fmtValue(v, sampleType);
  const rows = useMemo(() => functions(root), [root]);
  // A second click on the chosen function clears it.
  const pick = (name: string): void => {
    setFn(name === fn || name === root.name ? "" : name);
  };
  const highlight: Highlight = { search, fn };
  const table = (compact: boolean): JSX.Element => (
    <TopTable
      rows={filterRows(rows, search)}
      sum={root.total}
      fmt={fmt}
      fn={fn}
      onPick={pick}
      compact={compact}
    />
  );
  const graph = <FlameGraph root={root} fmt={fmt} highlight={highlight} onPick={pick} />;
  return (
    <div class="stack profile-view">
      <div class="inline">
        <Seg options={MODES} value={mode} onChange={setMode} label="Profile view" />
        <input
          type="search"
          placeholder="Search functions…"
          value={search}
          style={{ flex: "1 1 160px", minWidth: "120px" }}
          onInput={(e) => {
            setSearch(inputValue(e));
            setFn("");
          }}
        />
        {fn !== "" && (
          <button
            class="ghost"
            onClick={() => {
              setFn("");
            }}
          >
            Clear {fn}
          </button>
        )}
      </div>
      {root.total === 0 && <div class="empty">No samples yet.</div>}
      {root.total > 0 && mode === "table" && table(false)}
      {root.total > 0 && mode === "flame" && graph}
      {root.total > 0 && mode === "both" && (
        <div class="flame-both">
          <div class="flame-side" {...scrollRegion("Top functions")}>
            {table(true)}
          </div>
          {graph}
        </div>
      )}
      {root.total > 0 && mode === "sandwich" && (
        <SandwichView root={root} fn={fn || (rows[0]?.name ?? "")} picked={fn !== ""} fmt={fmt} />
      )}
    </div>
  );
}
