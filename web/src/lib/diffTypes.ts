// Types of the capture diff (POST /api/v1/captures/diff).
import type { Signal } from "./types";

export type DiffChange = "missing" | "new" | "changed";

export interface DiffWindow {
  capture: string;
  source?: "memory" | "store";
  from?: string;
  to?: string;
}

export interface DiffSide {
  items: number;
  names: number;
  scopes: number;
  keys: number;
}

export interface DiffAttribute {
  level: "resource" | "scope" | "item";
  key: string;
  change: DiffChange;
  items_a: number;
  items_b: number;
  distinct_a: number;
  distinct_b: number;
  delta: number;
  capped?: boolean;
}

export interface DiffName {
  name: string;
  change: DiffChange;
  count_a: number;
  count_b: number;
  series_a?: number;
  series_b?: number;
  delta?: number;
  capped?: boolean;
  missing_keys?: string[];
  new_keys?: string[];
}

export interface DiffResult {
  signal: Signal;
  name_kind: string;
  a: DiffSide;
  b: DiffSide;
  attributes: DiffAttribute[];
  names: DiffName[];
  scopes: DiffName[];
  truncated?: boolean;
}
