// The stages of the Pipeline page. A small module: the app router needs it
// before the Pipeline page code loads.
export const STAGES = ["receivers", "transforms", "sampling", "destinations", "simulate"] as const;
export type Stage = (typeof STAGES)[number];

export function stageOf(s: string | null): Stage {
  return STAGES.find((x) => x === s) ?? "receivers";
}
