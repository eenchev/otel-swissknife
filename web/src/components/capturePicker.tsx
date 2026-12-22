// CapturePicker is the one way to choose which captured data a view uses:
// Items, Span metrics, Flame graph, Replay, Compose and Simulation.
import type { JSX } from "preact";

import { api } from "../lib/api";
import { onMain } from "../lib/features";
import { usePoll } from "../lib/hooks";
import type { CaptureInfo, Signal } from "../lib/types";
import { Select, type SelectOption } from "./select";

/** captureName is "Live tail" for the tail of a signal, else the name of the filter. */
export function captureName(c: CaptureInfo): string {
  return c.tail ? "Live tail" : c.name || c.id;
}

/** captureLabel is the name, how full the buffer is, and paused when it is. */
export function captureLabel(c: CaptureInfo, withSignal = false): string {
  const sig = withSignal ? c.signal + ": " : "";
  const paused = c.paused ? " · paused" : "";
  return `${sig}${captureName(c)} · ${String(c.buffered)}/${String(c.capacity)} kept${paused}`;
}

/**
 * useCaptureList polls the captures of one signal, or of all signals when
 * signal is null.
 */
export function useCaptureList(
  signal: Signal | null,
  live = true,
): [CaptureInfo[], string | null, () => void] {
  const [d, err, reload] = usePoll(
    () => api<{ captures: CaptureInfo[] }>(signal ? `/captures?signal=${signal}` : "/captures"),
    [signal],
    3000,
    live,
  );
  return [d?.captures ?? [], err, reload];
}

/**
 * captureOr is the chosen capture. Without a choice it is the live tail
 * ("" is the tails of all signals), or on Main, which has no live tails,
 * the newest capture.
 */
export function captureOr(chosen: string, tail: string, captures: CaptureInfo[]): string {
  return chosen || (onMain() ? (captures.at(-1)?.id ?? "") : tail);
}

export function CapturePicker(props: {
  captures: CaptureInfo[];
  value: string;
  onChange: (id: string) => void;
  first?: SelectOption[]; // options before the captures, such as "all live tails"
  withSignal?: boolean; // the list has more than one signal
  label?: string;
}): JSX.Element {
  const options = [
    ...(props.first ?? []),
    ...props.captures.map((c) => ({ value: c.id, label: captureLabel(c, props.withSignal) })),
  ];
  return (
    <Select
      class="capture-pick"
      aria-label={props.label ?? "Capture"}
      title="Which captured items this view uses"
      value={props.value}
      options={options}
      onChange={props.onChange}
    />
  );
}
