// Types of the capture diff (POST /api/v1/captures/diff).
import type { Signal } from "./types";

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type DiffChange = "missing" | "new" | "changed";

export type DiffWindow = Schemas["api.diffWindow"];

export type DiffSide = Schemas["capdiff.Side"];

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
