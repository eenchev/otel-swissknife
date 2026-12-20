// The chart of a view folded into one row: the default, so the list of
// the view is on the first screen. The full chart is one click away.
import type { JSX } from "preact";

import { TimeChart } from "../components/chart";
import { HeadAction } from "../components/ui";
import type { SignalDetail } from "../lib/types";
import type { ChartView } from "./signalChart";

// CHART_KEY keeps the choice of the full chart or the strip.
const CHART_KEY = "osk-chart";

/** chartOpen is true when the user expanded the chart. The strip is the default. */
export function chartOpen(): boolean {
  return localStorage.getItem(CHART_KEY) === "open";
}

export function setChartOpen(open: boolean): void {
  if (open) {
    localStorage.setItem(CHART_KEY, "open");
  } else {
    localStorage.removeItem(CHART_KEY);
  }
}

/**
 * RateStrip is the chart folded into one row: the key numbers of the view
 * and a small line. It keeps the list of the view on the first screen.
 */
export function RateStrip(props: {
  d: SignalDetail;
  v: ChartView;
  onOpen: () => void;
  /** when is the range: "last 5 minutes". */
  when: string;
  step: number;
}): JSX.Element {
  const { d, v } = props;
  return (
    <div class="card rate-strip">
      <div class="strip-stats">{v.stats}</div>
      <div class="strip-spark">
        <TimeChart
          points={d.history}
          value={v.value}
          fmt={v.fmt}
          unit={v.line}
          overlays={v.overlays}
          height={40}
          compact
          step={props.step}
          label={v.line + " over the " + props.when}
        />
      </div>
      <HeadAction
        icon="expand"
        label="Chart"
        title={"Show the full chart of the " + props.when}
        onClick={props.onOpen}
      />
    </div>
  );
}
