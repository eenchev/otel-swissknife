// The size stats of the OTel Arrow receiver and destinations.
import type { Signal } from "./types";

export interface ArrowSizeRow {
  side: "receiver" | "destination";
  name: string;
  signal: Signal;
  batches: number;
  arrow_bytes: number;
  otlp_bytes: number;
  ratio: number;
}

export interface ArrowReport {
  rows: ArrowSizeRow[];
}
