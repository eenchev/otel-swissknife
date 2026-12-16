// useOTTLLint checks each line of a draft transform or filter step.
import { useEffect, useState } from "preact/hooks";

import type { Mark } from "../components/lintEditor";
import { api } from "./api";
import { useDebounced } from "./hooks";

export interface ExprDiag {
  index: number;
  severity: "error" | "warning";
  message: string;
}

// toMarks puts each finding under its whole line.
export function toMarks(lines: string[], ds: ExprDiag[]): Mark[] {
  return ds.map((d) => {
    const l = lines[d.index] ?? "";
    const ind = l.length - l.trimStart().length;
    return {
      severity: d.severity,
      message: d.message,
      line: d.index + 1,
      col: ind + 1,
      end_col: Math.max(l.trimEnd().length + 1, ind + 2),
    };
  });
}

export function useOTTLLint(
  type: string,
  signal: string,
  context: string,
  lines: string[],
): Mark[] {
  const key = useDebounced(JSON.stringify([type, signal, context, lines]), 300);
  const [marks, setMarks] = useState<Mark[]>([]);
  useEffect(() => {
    const [t, s, c, exprs] = JSON.parse(key) as [string, string, string, string[]];
    let stale = false;
    api<{ diagnostics: ExprDiag[] }>("/lint/ottl", {
      method: "POST",
      body: { type: t, signal: s, context: c, exprs: exprs.map((e) => e.trim()) },
    })
      .then((r) => {
        if (!stale) {
          setMarks(toMarks(exprs, r.diagnostics));
        }
      })
      .catch(() => {
        // The step's own error shows on save.
      });
    return () => {
      stale = true;
    };
  }, [key]);
  return marks;
}
