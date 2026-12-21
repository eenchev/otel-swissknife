// The groups of the self-metrics (/metrics and OTLP): a switch for each
// group. The core group is always on.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import { onMain } from "../lib/features";
import { usePoll } from "../lib/hooks";

export interface MetricGroup {
  name: string;
  default: boolean;
  always?: boolean;
  help: string;
  enabled: boolean;
}

/** groupsBody is the PUT body: every group that is not at its default. */
export function groupsBody(groups: MetricGroup[]): { groups: Record<string, boolean> } {
  const out: Record<string, boolean> = {};
  for (const g of groups) {
    if (!g.always && g.enabled !== g.default) {
      out[g.name] = g.enabled;
    }
  }
  return { groups: out };
}

export function SelfMetricsCard({ live }: { live: boolean }): JSX.Element {
  const [data, err, reload] = usePoll(
    () => api<{ groups: MetricGroup[] }>("/self-metrics"),
    [],
    10000,
    live,
  );
  const [error, setError] = useState<string | null>(null);
  if (!data) {
    return <div class="card">{err ? <ErrorBanner text={err} /> : <Loading />}</div>;
  }
  const toggle = (name: string, on: boolean): void => {
    setError(null);
    const next = data.groups.map((g) => (g.name === name ? { ...g, enabled: on } : g));
    api("/self-metrics", { method: "PUT", body: groupsBody(next) }).then(reload, (e: unknown) => {
      setError(message(e));
    });
  };
  return (
    <div class="card">
      <div class="head">
        <h2>
          Self-metrics
          <Help doc="self-metrics.md">
            The groups of the own metrics on /metrics and in the OTLP export. Each group is one row
            of the Grafana dashboard.
          </Help>
        </h2>
      </div>
      {onMain() && (
        <div class="hint">
          The groups of this Main process only. Each ingestor and analyzer sets its own groups in
          its config file (self_metrics.groups).
        </div>
      )}
      <div class="group-grid">
        {data.groups.map((g) => (
          <label key={g.name} class="check group-row">
            <input
              type="checkbox"
              role="switch"
              class="switch"
              checked={g.enabled}
              disabled={g.always}
              onChange={(e) => {
                toggle(g.name, e.currentTarget.checked);
              }}
            />{" "}
            <span class="mono">{g.name}</span> <span class="hint">{g.help}</span>
          </label>
        ))}
      </div>
      <ErrorBanner text={error} />
    </div>
  );
}
