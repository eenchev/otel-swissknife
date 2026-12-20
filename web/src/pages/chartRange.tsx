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
