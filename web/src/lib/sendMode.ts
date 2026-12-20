// The tabs of the Send page and their links.
import type { Signal } from "./types";

export const SEND_MODES = [
  ["compose", "Compose"],
  ["resend", "Resend"],
  ["replay", "Replay"],
  ["load", "Load"],
] as const;

export type SendMode = (typeof SEND_MODES)[number][0];

export function modeOf(v: string | null): SendMode {
  return SEND_MODES.find(([k]) => k === v)?.[0] ?? "compose";
}

export function sendHref(signal: Signal, mode: SendMode, capture?: string): string {
  const c = capture ? "&capture=" + encodeURIComponent(capture) : "";
  return `#/composer?signal=${signal}&mode=${mode}${c}`;
}
