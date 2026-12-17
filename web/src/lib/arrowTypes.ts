// The size stats of the OTel Arrow receiver and destinations.
import type { Signal } from "./types";

export interface ArrowSizeRow {
  side: "receiver" | "destination";
  name: string;
  signal: Signal;
  batches: number;
  arrow_bytes: number;
  otlp_bytes: number;
  otlp_zstd_bytes: number;
  ratio: number;
  ratio_zstd: number;
}

export interface ArrowReport {
  rows: ArrowSizeRow[];
}
