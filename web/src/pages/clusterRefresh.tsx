// The refresh control of the Cluster page: a Refresh button, the
// auto-refresh interval and the time of the data on the screen.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Select } from "../components/select";
import { fmtTime } from "../lib/format";
import { reloadPolls } from "../lib/hooks";
import { STATUS_POLL } from "./clusterShared";

const OFF = 0;
const DEFAULT = 30_000;

const CHOICES = [
  { ms: OFF, label: "Off" },
  { ms: STATUS_POLL, label: "10s" },
  { ms: DEFAULT, label: "30s" },
  { ms: 60_000, label: "1m" },
  { ms: 300_000, label: "5m" },
  { ms: 900_000, label: "15m" },
];

const KEY = "osk-cluster-refresh";

/** allowed are the choices that are not faster than the heartbeat of the processes. */
function allowed(heartbeat: number): typeof CHOICES {
  return CHOICES.filter((c) => c.ms === OFF || c.ms >= heartbeat);
}

/**
 * refreshMs is the interval in use for a choice (0 is off). A choice that is
 * faster than the heartbeat becomes the next one that is not.
 */
export function refreshMs(choice: number, heartbeat: number): number {
  if (choice === OFF) {
    return OFF;
  }
  return allowed(heartbeat).find((c) => c.ms !== OFF && c.ms >= choice)?.ms ?? heartbeat;
}

/** useRefresh is the interval that the user chose, kept in the browser. */
export function useRefresh(): [number, (ms: number) => void] {
  const [choice, setLocal] = useState(() => {
    const kept = localStorage.getItem(KEY);
    return CHOICES.find((c) => String(c.ms) === kept)?.ms ?? DEFAULT;
  });
  const set = (ms: number): void => {
    setLocal(ms);
    localStorage.setItem(KEY, String(ms));
  };
  return [choice, set];
}

export function RefreshControl(props: {
  every: number;
  heartbeat: number;
  /** The Live switch of the top bar is off: only the button refreshes. */
  paused: boolean;
  /** The time when Main read the data from the shared storage. */
  read: string;
  onChange: (ms: number) => void;
}): JSX.Element {
  const { every } = props;
  const options = allowed(props.heartbeat);
  if (!options.some((c) => c.ms === every)) {
    // The heartbeat is slower than the longest choice.
    options.push({ ms: every, label: `${String(Math.round(every / 60_000))}m` });
  }
  return (
    <div class="head-tools">
      <button
        title="Read the state now. Main reads the shared storage at most each 10 seconds."
        onClick={reloadPolls}
      >
        Refresh
      </button>
      <label class="inline hint">
        Auto-refresh
        <Select
          value={String(every)}
          disabled={props.paused}
          title={
            props.paused ? "The pages are paused. Click Paused in the top bar to go live." : ""
          }
          options={options.map((c) => ({ value: String(c.ms), label: c.label }))}
          onChange={(v) => {
            props.onChange(Number(v));
          }}
        />
      </label>
      <span class="hint" title="When Main read the shared storage">
        As of {fmtTime(props.read).split(".")[0]}
      </span>
    </div>
  );
}
