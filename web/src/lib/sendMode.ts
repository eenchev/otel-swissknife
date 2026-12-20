// The tabs of the Send page and their links.
import type { Signal } from "./types";

export const SEND_MODES = [
  ["compose", "Compose"],
  ["replay", "Replay"],
] as const;

export type SendMode = (typeof SEND_MODES)[number][0];

/** SendHow is how Compose sends its request: once (or a few times), or as a load run. */
export type SendHow = "once" | "load";

// modeOf reads the tab. The old tabs open Compose: resend loads the
// capture into the editor, and load opens the load run.
export function modeOf(v: string | null): SendMode {
  return SEND_MODES.find(([k]) => k === v)?.[0] ?? "compose";
}

export function howOf(v: string | null): SendHow {
  return v === "load" ? "load" : "once";
}

export function sendHref(signal: Signal, mode: SendMode | "load", capture?: string): string {
  const c = capture ? "&capture=" + encodeURIComponent(capture) : "";
  return `#/composer?signal=${signal}&mode=${mode}${c}`;
}
