// The summary line of Collector config lint findings, for the editors of
// the Collector page and of the OpAMP remote config.
import type { Mark } from "../components/lintEditor";

export function counts(marks: Mark[]): string {
  const e = marks.filter((m) => m.severity === "error").length;
  const w = marks.length - e;
  if (marks.length === 0) {
    return "No problems found.";
  }
  return `${String(e)} error${e === 1 ? "" : "s"}, ${String(w)} warning${w === 1 ? "" : "s"}.`;
}
