// DimRows edits a dimension list of the span-metrics preview as rows: a
// name or glob and a default value side by side, + adds a row and ✕
// removes one.
import type { JSX } from "preact";

import { inputValue } from "../lib/hooks";
import type { SpanMetricsDimension } from "../lib/spanMetricsTypes";

/** DimRow is one row: key is an attribute name or a glob. */
export interface DimRow {
  key: string;
  value: string;
}

/** isGlob tells a glob (with *, ?, [ or {) from a name. */
export function isGlob(key: string): boolean {
  return /[*?[{]/.test(key);
}

/** toDimensions makes the API dimensions of the rows; empty rows are left out. */
export function toDimensions(rows: DimRow[]): SpanMetricsDimension[] {
  return rows
    .map((r) => ({ key: r.key.trim(), value: r.value.trim() }))
    .filter((r) => r.key !== "")
    .map((r) => {
      if (isGlob(r.key)) {
        return { glob: r.key };
      }
      return r.value === "" ? { name: r.key } : { name: r.key, default: r.value };
    });
}

export function DimRows(props: {
  label: string;
  rows: DimRow[];
  keyPlaceholder: string;
  onChange: (rows: DimRow[]) => void;
}): JSX.Element {
  const { label, rows, onChange } = props;
  const setRow = (i: number, patch: Partial<DimRow>): void => {
    onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  };
  return (
    <div class="field">
      {label}
      <div class="rules">
        {rows.map((r, i) => {
          const glob = isGlob(r.key);
          const n = String(i + 1);
          return (
            <div class="dim-row" key={i}>
              <input
                class="mono"
                aria-label={`${label} ${n}: name or glob`}
                placeholder={props.keyPlaceholder}
                value={r.key}
                onInput={(e) => {
                  setRow(i, { key: inputValue(e) });
                }}
              />
              <input
                class="mono"
                aria-label={`${label} ${n}: default`}
                placeholder={glob ? "no default" : "default"}
                disabled={glob}
                value={glob ? "" : r.value}
                onInput={(e) => {
                  setRow(i, { value: inputValue(e) });
                }}
              />
              <button
                class="ghost"
                title="Remove"
                aria-label={`Remove ${label} ${n}`}
                onClick={() => {
                  onChange(rows.filter((_, j) => j !== i));
                }}
              >
                ✕
              </button>
            </div>
          );
        })}
        <div>
          <button
            class="ghost"
            aria-label={`Add ${label}`}
            onClick={() => {
              onChange([...rows, { key: "", value: "" }]);
            }}
          >
            + dimension
          </button>
        </div>
      </div>
    </div>
  );
}
