// Capture bundles: one JSON file with the items and stats of a capture,
// with sensitive values masked, to attach to a bug report. Import shows
// the items of a bundle again as a new paused capture.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import { fmtTime } from "../lib/format";
import type { CaptureInfo, Imported } from "../lib/types";

export interface ImportAnswer {
  capture: CaptureInfo;
  stats: { items: number; errors: number; requests: number };
}

export function ExportBundle({ id }: { id: string }): JSX.Element {
  return (
    <a
      class="btn"
      href={`/api/v1/captures/${id}/bundle?download=1`}
      title="One JSON file with the items, the filter and stats, with sensitive values masked, for a bug report"
    >
      Export bundle
    </a>
  );
}

// importedText tells where an imported capture comes from.
export function importedText(i: Imported): string {
  const from = i.from ? ` by otel-swissknife ${i.from}` : "";
  const masked = i.redacted ? `, ${String(i.masked)} values masked` : ", not redacted";
  return `Imported from a bundle made ${fmtTime(i.bundled)}${from}${masked}.`;
}

// ImportBundle reads a bundle file and opens the new capture: on this
// page when the signal is the same, else on the page of its signal.
export function ImportBundle(props: {
  signal: string;
  onImported: (id: string) => void;
}): JSX.Element {
  const [err, setErr] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);
  const load = async (file: File): Promise<void> => {
    setErr(null);
    setDone(null);
    try {
      const body: unknown = JSON.parse(await file.text());
      const a = await api<ImportAnswer>("/captures/import", { method: "POST", body });
      const s = a.stats;
      setDone(
        `Imported ${String(s.items)} items (${String(s.errors)} errors, ${String(s.requests)} requests).`,
      );
      if (a.capture.signal === props.signal) {
        props.onImported(a.capture.id);
      } else {
        location.hash = `#/${a.capture.signal}?capture=${a.capture.id}`;
      }
    } catch (e) {
      setErr(message(e));
    }
  };
  return (
    <label class="btn" title="Show the items of a bundle file again, as a new paused capture">
      Import bundle
      <input
        type="file"
        accept=".json,application/json"
        hidden
        onChange={(e) => {
          const f = e.currentTarget.files?.[0];
          e.currentTarget.value = "";
          if (f) {
            void load(f);
          }
        }}
      />
      <ErrorBanner text={err} />
      {done && <span class="hint"> {done}</span>}
    </label>
  );
}
