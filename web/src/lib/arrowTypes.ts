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

// ArrowStreams are the open and the refused streams of the receiver.
export interface ArrowStreams {
  open: number;
  max: number; // 0: no limit
  refused: number;
}

export interface ArrowReport {
  rows: ArrowSizeRow[];
  streams: ArrowStreams;
}
