// Types of the destination comparison (POST /api/v1/compare).
import type { Signal } from "./types";

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type CompareCount = Schemas["compare.Count"];

export interface CompareDest {
  name: string;
  protocol: string;
  endpoint?: string;
  ok: number;
  partial: number;
  failed: number;
  accepted: number;
  rejected: number;
  latency_ms: { avg: number; p50: number; max: number };
  codes: CompareCount[];
  errors: CompareCount[];
}

export interface CompareResult {
  /** On Main: the ingestor that ran the compare. */
  ingestor?: string;
  signal: Signal;
  items: number;
  requests: number;
  skipped: number;
  duration_ms: number;
  destinations: CompareDest[];
  differences: string[];
  at: string;
}
