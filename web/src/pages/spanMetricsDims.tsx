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

/** DEFAULT_DIMENSIONS are always in a series; a list cannot add them again. */
const DEFAULT_DIMENSIONS = [
  "service.name",
  "span.name",
  "span.kind",
  "status.code",
  "collector.instance.id",
];

/**
 * globRegExp converts a glob as the connector reads it (gobwas/glob with
 * "." as the separator) to a RegExp, or gives null for a bad glob.
 */
export function globRegExp(glob: string): RegExp | null {
  const st: GlobState = { glob, i: 0, depth: 0, out: "" };
  while (st.i < glob.length) {
    const c = glob.charAt(st.i);
    const handle = GLOB_TOKENS[c];
    if (handle === undefined) {
      st.out += escapeRe(c);
    } else if (!handle(st)) {
      return null;
    }
    st.i++;
  }
  if (st.depth !== 0) return null;
  try {
    return new RegExp(`^${st.out}$`);
  } catch {
    return null;
  }
}

interface GlobState {
  glob: string;
  i: number;
  depth: number;
  out: string;
}

/** GLOB_TOKENS add the RegExp of one special character; false is a bad glob. */
const GLOB_TOKENS: Record<string, (st: GlobState) => boolean> = {
  "\\": (st) => {
    st.i++;
    if (st.i >= st.glob.length) return false;
    st.out += escapeRe(st.glob.charAt(st.i));
    return true;
  },
  "*": (st) => {
    const any = st.glob.charAt(st.i + 1) === "*";
    if (any) st.i++;
    st.out += any ? ".*" : "[^.]*";
    return true;
  },
  "?": (st) => {
    st.out += "[^.]";
    return true;
  },
  "[": (st) => {
    const end = st.glob.indexOf("]", st.i + 1);
    let body = end < 0 ? "" : st.glob.slice(st.i + 1, end);
    const neg = body.startsWith("!");
    if (neg) body = body.slice(1);
    if (body === "") return false;
    st.out += `[${neg ? "^" : ""}${body.replace(/[\\\]^]/g, "\\$&")}]`;
    st.i = end;
    return true;
  },
  "]": () => false,
  "{": (st) => {
    st.depth++;
    st.out += "(?:";
    return true;
  },
  "}": (st) => {
    if (st.depth === 0) return false;
    st.depth--;
    st.out += ")";
    return true;
  },
  ",": (st) => {
    st.out += st.depth > 0 ? "|" : ",";
    return true;
  },
};

function escapeRe(c: string): string {
  return c.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/**
 * dimErrors checks the rows as the connector does and gives one message
 * per row, or "" when the row is good. Empty rows are good: the preview
 * leaves them out.
 */
export function dimErrors(rows: DimRow[]): string[] {
  const keys = rows.map((r) => r.key.trim());
  const names = keys.filter((k) => k !== "" && !isGlob(k));
  return rows.map((r, i) => {
    const key = keys[i] ?? "";
    if (key === "") {
      return r.value.trim() === "" ? "" : "Give a name for this default.";
    }
    // eslint-disable-next-line no-control-regex
    if (/[\s\u0000-\u001f\u007f]/.test(key)) {
      return "A name cannot have spaces or control characters.";
    }
    if (isGlob(key)) {
      const re = globRegExp(key);
      if (re === null) return "Bad glob: close each [ ] and { }.";
      const hit = [...DEFAULT_DIMENSIONS, ...names].find((n) => re.test(n));
      return hit === undefined ? "" : `The glob matches the dimension ${hit}.`;
    }
    if (DEFAULT_DIMENSIONS.includes(key)) {
      return `${key} is a default dimension.`;
    }
    return names.indexOf(key) === names.lastIndexOf(key) ? "" : `${key} is two times in the list.`;
  });
}

/** dimsValid tells if all rows of all lists are good. */
export function dimsValid(...lists: DimRow[][]): boolean {
  return lists.every((rows) => dimErrors(rows).every((e) => e === ""));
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
  const errs = dimErrors(rows);
  return (
    <div class="field">
      {label}
      <div class="rules">
        {rows.map((r, i) => {
          const glob = isGlob(r.key);
          const n = String(i + 1);
          const err = errs[i] ?? "";
          const errId = `${label.replace(/\W+/g, "-")}-${n}-err`;
          return (
            <div class="dim-row" key={i}>
              <input
                class="mono"
                aria-label={`${label} ${n}: name or glob`}
                aria-invalid={err === "" ? undefined : true}
                aria-describedby={err === "" ? undefined : errId}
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
              {err !== "" && (
                <div class="dim-err" id={errId}>
                  {err}
                </div>
              )}
            </div>
          );
        })}
        <div>
          <button
            class="ghost flush-left"
            aria-label={`Add dimension to ${label}`}
            onClick={() => {
              onChange([...rows, { key: "", value: "" }]);
            }}
          >
            + Add dimension
          </button>
        </div>
      </div>
    </div>
  );
}
