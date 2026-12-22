// UnsavedPill is the one place that says the running config differs from
// the config file. It links to the card of the config file, where Save is.
import type { JSX } from "preact";

import { api } from "../lib/api";
import { onMain } from "../lib/features";
import { usePoll } from "../lib/hooks";
import type { ConfigFile } from "../lib/types";

/** pillText is the text of the pill, or null when the file and the UI agree. */
export function pillText(st: ConfigFile | null): [string, string] | null {
  if (!st) {
    return null;
  }
  if (st.autosave_error) {
    return ["Autosave failed", "The last autosave failed: " + st.autosave_error];
  }
  if (st.changed_on_disk) {
    return ["File changed", "The config file changed on disk. Click to review it."];
  }
  if (!st.modified) {
    return null;
  }
  const n = st.diff.filter((l) => l.op !== " ").length;
  const what = n === 1 ? "1 unsaved change" : `${String(n || "")} unsaved changes`.trim();
  return [what, "The running config differs from the config file. Click to save it."];
}

export function UnsavedPill({ live }: { live: boolean }): JSX.Element | null {
  const [st] = usePoll(() => api<ConfigFile>("/config/file"), [], 5000, live);
  const t = pillText(st);
  if (!t) {
    return null;
  }
  return (
    <a class="unsaved-pill" href={onMain() ? "#/cluster?tab=telemetry" : "#/settings"} title={t[1]}>
      <span class="dot" aria-hidden="true" />
      <span>{t[0]}</span>
      <span class="wide-only"> · Save</span>
    </a>
  );
}
