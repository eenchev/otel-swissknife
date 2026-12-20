import { api, message } from "./api";
import { tell } from "../components/dialog";
import type { ComposeLoad, Signal } from "./types";

const LOAD_KEY = "osk-composer-load";

interface FromCapture {
  capture: string;
  seqs?: number[];
  trace_id?: string;
  all?: boolean;
}

export function fromCapture(req: FromCapture): Promise<ComposeLoad> {
  return api<ComposeLoad>("/compose/from-capture", { method: "POST", body: req });
}

// openInComposer loads captured data into the composer: either a
// from-capture request or an already fetched snapshot.
export async function openInComposer(source: FromCapture | ComposeLoad): Promise<void> {
  try {
    const res = "otlp" in source ? source : await fromCapture(source);
    sessionStorage.setItem(LOAD_KEY, JSON.stringify({ signal: res.signal, otlp: res.otlp }));
    location.hash = "#/composer?signal=" + res.signal;
  } catch (e) {
    void tell({ title: "Cannot open the data", text: message(e) });
  }
}

// takeComposerLoad returns (once) what openInComposer stored.
export function takeComposerLoad(): { signal: Signal; otlp: string } | null {
  const v = sessionStorage.getItem(LOAD_KEY);
  sessionStorage.removeItem(LOAD_KEY);
  return v ? (JSON.parse(v) as { signal: Signal; otlp: string }) : null;
}
