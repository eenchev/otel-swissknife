// The draft that a Pipeline stage hands to the Simulation stage: "Simulate
// this change" stores it, and the Simulation stage takes it once.
import { parse, stringify } from "yaml";

const KEY = "osk-sim-draft";

/** openSimulation opens the Simulation stage with the draft sections. */
export function openSimulation(sections: Record<string, unknown>): void {
  sessionStorage.setItem(KEY, stringify(sections));
  location.hash = "#/pipeline?stage=simulate";
}

/** takeSimDraft returns the stored draft YAML once, or null. */
export function takeSimDraft(): string | null {
  const d = sessionStorage.getItem(KEY);
  sessionStorage.removeItem(KEY);
  return d;
}

type Sections = Record<string, unknown>;

function sectionsOf(text: string): Sections {
  try {
    const v: unknown = parse(text);
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Sections) : {};
  } catch {
    return {};
  }
}

/** mergeDraft puts the sections of the handed-over draft over the live draft. */
export function mergeDraft(live: string, handed: string): string {
  return stringify({ ...sectionsOf(live), ...sectionsOf(handed) });
}

/** tailPolicies are the tail-sampling policies of a draft, or []. */
export function tailPolicies(draft: string): unknown[] {
  const s = sectionsOf(draft).sampling as { tail?: { policies?: unknown } } | undefined;
  const p = s?.tail?.policies;
  return Array.isArray(p) ? p : [];
}

/** draftProcessors are the transform and filter steps of a draft, or []. */
export function draftProcessors(draft: string): { signal?: string }[] {
  const p = sectionsOf(draft).processors;
  return Array.isArray(p) ? (p as { signal?: string }[]) : [];
}
