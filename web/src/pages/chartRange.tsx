// The time range of the rate chart: the live 5 minutes, or a longer range
// from the stats history.
import type { JSX } from "preact";

import { Select } from "../components/select";
import { LIVE, RANGES } from "../lib/statsRange";

/** ChartRange is the time range of the chart and the state of its history. */
export interface ChartRange {
  value: string;
  set: (r: string) => void;
  /** step is the seconds of one point (1 live). */
  step: number;
  /** horizon (Unix seconds): the raw items before it expired. */
  horizon?: number;
  err: string | null;
  /** instances are the ingestors whose histories Main sums; absent elsewhere. */
  instances?: string[];
  /** missing are the ingestors whose history Main could not read. */
  missing?: string[];
  /** instance is the ingestor of a drill-down on Main ("" for all). */
  instance?: string;
  setInstance?: (id: string) => void;
}

export const LIVE_RANGE: ChartRange = { value: LIVE, set: () => undefined, step: 1, err: null };

export function RangeSelect({ range }: { range: ChartRange }): JSX.Element {
  return (
    <Select
      value={range.value}
      options={RANGES}
      onChange={range.set}
      aria-label="Time range"
      title="Older ranges come from the stats history, also after the raw items expired"
    />
  );
}

/**
 * InstanceSelect picks one ingestor of the cluster history on Main, or
 * the sum of all of them.
 */
export function InstanceSelect({ range }: { range: ChartRange }): JSX.Element | null {
  const { instances, setInstance } = range;
  const value = range.instance ?? "";
  if (!setInstance || (!instances?.length && !value)) {
    return null;
  }
  const ids = value && !instances?.includes(value) ? [value] : (instances ?? []);
  const options = [
    { value: "", label: `All ingestors (${String(instances?.length ?? 0)})` },
    ...ids.map((id) => ({ value: id, label: id })),
  ];
  return (
    <Select
      value={value}
      options={options}
      onChange={setInstance}
      aria-label="Ingestor"
      title="The history of one ingestor, or the sum of all ingestors"
    />
  );
}

/** missingNote tells which ingestors the sums of the history leave out. */
export function missingNote(range: ChartRange): string {
  const m = range.missing ?? [];
  return m.length ? `No stats history of ${m.join(", ")}: the sums do not include it.` : "";
}
