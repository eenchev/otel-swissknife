// Load generator: send the composed request again and again, at a rate,
// with workers, for a duration or a number of requests.
import type { JSX } from "preact";
import { askConfirm } from "../components/dialog";
import { useState } from "preact/hooks";

import { Check, ErrorBanner, NumberField, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ofIngestor, runPath } from "../lib/features";
import { fmtBytes, fmtMs, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { LoadStatus } from "../lib/loadTypes";

export interface Load {
  rate: number;
  duration_s: number;
  requests: number;
  workers: number;
  capture: boolean;
}

export const defaultLoad: Load = {
  rate: 10,
  duration_s: 60,
  requests: 0,
  workers: 4,
  capture: false,
};

// loadText says in words what a load does.
export function loadText(l: Load): string {
  const stop: string[] = [];
  if (l.duration_s > 0) {
    stop.push(`${String(l.duration_s)} s`);
  }
  if (l.requests > 0) {
    stop.push(`${String(l.requests)} requests`);
  }
  const until = stop.length ? `for ${stop.join(" or ")}` : "for 60 s";
  return `${String(l.rate)} requests/s with ${String(l.workers)} workers ${until}`;
}

const fields: {
  key: Exclude<keyof Load, "capture">;
  label: string;
  unit: string;
  none?: string;
}[] = [
  { key: "rate", label: "Rate", unit: "requests/s" },
  { key: "duration_s", label: "Duration", unit: "s", none: "no limit" },
  { key: "requests", label: "Requests", unit: "requests", none: "no limit" },
  { key: "workers", label: "Workers", unit: "in flight" },
];

function LoadFields({ l, set }: { l: Load; set: (p: Partial<Load>) => void }): JSX.Element {
  return (
    <div class="form-grid short">
      {fields.map((f) => (
        <NumberField
          key={f.key}
          label={f.label}
          unit={f.unit}
          none={f.none}
          value={l[f.key]}
          onChange={(v) => {
            set({ [f.key]: v });
          }}
        />
      ))}
      <Check
        checked={l.capture}
        onChange={(v) => {
          set({ capture: v });
        }}
      >
        capture the requests (proxy route only)
      </Check>
    </div>
  );
}

const pills: Record<LoadStatus["state"], string> = {
  running: "ok",
  done: "idle",
  stopped: "disabled",
  failed: "error",
};

function LoadRow({ r, onStop }: { r: LoadStatus; onStop: () => void }): JSX.Element {
  const to = r.spec.route === "proxy" ? "the proxy pipeline" : (r.spec.target?.destination ?? "");
  return (
    <tr>
      <td>
        <Pill state={pills[r.state]}>{r.state}</Pill>
      </td>
      <td>
        {r.spec.signal} to {to}
        {r.ingestor && ` via ingestor ${r.ingestor}`}
        <div class="hint">
          {fmtNum(r.spec.rate)}/s target · {fmtNum(r.rate_actual)}/s actual
        </div>
      </td>
      <td>
        {fmtNum(r.sent)} requests · {fmtNum(r.items)} items · {fmtBytes(r.bytes)}
        {r.errors > 0 && <span title={r.error}> · {fmtNum(r.errors)} errors</span>}
        <div class="hint">
          latency avg {fmtMs(r.latency_avg_ms)} · max {fmtMs(r.latency_max_ms)}
        </div>
      </td>
      <td>{r.state === "running" && <button onClick={onStop}>Stop</button>}</td>
    </tr>
  );
}

// LoadCard starts load runs of the request that body() gives.
export function LoadCard({
  body,
  target,
  noTarget = false,
  live,
}: {
  body: () => unknown;
  target: string;
  noTarget?: boolean; // true: a direct route with no destination chosen
  live: boolean;
}): JSX.Element {
  const [l, setL] = useState<Load>(defaultLoad);
  const [err, setErr] = useState<string | null>(null);
  const [runs, , reload] = usePoll(() => api<{ loads: LoadStatus[] }>("/loads"), [], 1000, live);
  const start = async (): Promise<void> => {
    if (
      !(await askConfirm({
        title: "Start the load?",
        text: `Send ${loadText(l)} to ${target}.`,
        ok: "Start load",
      }))
    ) {
      return;
    }
    try {
      setErr(null);
      const b = body() as Record<string, unknown>;
      await api(ofIngestor("/loads"), { method: "POST", body: { ...b, ...l } });
      reload();
    } catch (e) {
      setErr(message(e));
    }
  };
  const stop = (r: LoadStatus): void => {
    void api(runPath("loads", r, "/stop"), { method: "POST" }).then(reload, (e: unknown) => {
      setErr(message(e));
    });
  };
  const list = runs?.loads ?? [];
  return (
    <div class="card stack">
      <h2>Load generator</h2>
      <div class="hint">
        Sends this request again and again. Placeholders and edits make each request new.
      </div>
      <LoadFields
        l={l}
        set={(p) => {
          setL({ ...l, ...p });
        }}
      />
      <ErrorBanner text={err} />
      <div class="inline">
        <button class="primary" disabled={noTarget} onClick={() => void start()}>
          Start load
        </button>
        <span class="hint">
          {loadText(l)} to {target}.
        </span>
      </div>
      {list.length > 0 && (
        <table>
          <tbody>
            {list.map((r) => (
              <LoadRow
                key={runPath("loads", r)}
                r={r}
                onStop={() => {
                  stop(r);
                }}
              />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
