// The draft that a Pipeline stage hands to the Simulation stage: "Simulate
// this change" stores it, and the Simulation stage takes it once.
import { stringify } from "yaml";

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
