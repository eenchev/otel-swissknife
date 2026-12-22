// The own settings of a process: its self-metric groups, its logs and its
// OTLP export. On Main, a list selects the process: Main itself, or an
// ingestor or an analyzer, whose changes are overrides of that instance.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Select } from "../components/select";
import { api, message } from "../lib/api";
import type { InstancePage } from "../lib/clusterTypes";
import { onMain } from "../lib/features";
import { MAIN_POLL, usePoll } from "../lib/hooks";
import { InstanceState, type SettingsRole } from "./clusterPublish";
import { SelfMetricsCard } from "./selfMetrics";
import { SelfTelemetryCard } from "./selfTelemetry";

/** Own is what a card of a process needs. */
export interface OwnProps {
  live: boolean;
  /** The instance on Main; empty is the process that serves the page. */
  instance?: string;
  /** onSaved runs after each change. */
  onSaved?: () => void;
}

export interface Own<T> {
  data: T | null;
  err: string | null;
  /** The error of the last change. */
  error: string | null;
  put: (body: unknown) => void;
}

/**
 * useOwn reads and changes the settings at path. Another instance applies a
 * change a little later: until then, the page shows the wanted settings.
 */
export function useOwn<T>(path: string, props: OwnProps): Own<T> {
  const id = props.instance ?? "";
  const url = id ? `${path}?instance=${encodeURIComponent(id)}` : path;
  const [now, err, reload] = usePoll(() => api<T>(url), [url], id ? MAIN_POLL : 10000, props.live);
  const [sent, setSent] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const applied = sent !== null && JSON.stringify(sent) === JSON.stringify(now);
  useEffect(() => {
    if (applied) {
      setSent(null);
    }
  }, [applied]);
  const put = (body: unknown): void => {
    setError(null);
    api<T>(url, { method: "PUT", body }).then(
      (v) => {
        setSent(id ? v : null);
        reload();
        props.onSaved?.();
      },
      (e: unknown) => {
        setError(message(e));
      },
    );
  };
  return { data: sent ?? now, err, error, put };
}

export function OwnSettings({ live }: { live: boolean }): JSX.Element {
  const main = onMain();
  const [id, setId] = useState("");
  const [saved, setSaved] = useState(0);
  const [page] = usePoll(
    () =>
      main ? api<InstancePage>("/cluster/instances?current=true&limit=500") : Promise.resolve(null),
    [main],
    2 * MAIN_POLL,
    main && live,
  );
  const others = (page?.instances ?? []).filter((i) => i.role !== "main" && i.health !== "offline");
  const role: SettingsRole =
    others.find((i) => i.instance_id === id)?.role === "analyzer" ? "analyzer" : "ingestor";
  const card = {
    live,
    instance: id,
    onSaved: () => {
      setSaved(saved + 1);
    },
  };
  return (
    <>
      {main && (
        <div class="card inline pad">
          <span>Logs and metrics of</span>
          <Select
            aria-label="Process"
            value={id}
            options={[
              { value: "", label: "this Main process" },
              ...others.map((i) => ({
                value: i.instance_id,
                label: `${i.role} ${i.instance_id}`,
              })),
            ]}
            onChange={setId}
          />
          <span class="hint">
            For all ingestors or all analyzers at one time, use{" "}
            <a href="#/cluster?tab=settings">Cluster settings</a>.
          </span>
        </div>
      )}
      {id !== "" && <InstanceState key={id} id={id} role={role} saved={saved} />}
      <SelfMetricsCard key={`m-${id}`} {...card} />
      <SelfTelemetryCard key={`t-${id}`} {...card} />
    </>
  );
}
