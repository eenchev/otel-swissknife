// Types of the load generator API.
import type { Signal } from "./types";

// A load run of the load generator (POST /api/v1/loads).
interface LoadSpec {
  signal: Signal;
  route: "direct" | "proxy";
  target?: { destination: string };
  rate: number;
  duration_s?: number;
  requests?: number;
  workers?: number;
  capture?: boolean;
}

export interface LoadStatus {
  id: string;
  /** On Main: the ingestor that runs the load. */
  ingestor?: string;
  spec: LoadSpec;
  state: "running" | "done" | "stopped" | "failed";
  started: string;
  finished?: string;
  sent: number;
  errors: number;
  items: number;
  bytes: number;
  rate_actual: number;
  latency_avg_ms: number;
  latency_max_ms: number;
  error?: string;
}
