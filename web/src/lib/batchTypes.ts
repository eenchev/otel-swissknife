// The batching of a destination, and the batches it sent.
import type { DestAnswer, Signal } from "./types";

export interface Batch {
  enabled: boolean;
  max_items?: number;
  max_bytes?: string;
  timeout?: string;
}

export interface BatchInfo {
  id: number;
  requests: number;
  items: number;
  bytes: number;
}

export interface BatchRecord extends BatchInfo {
  signal: Signal;
  request_ids: number[];
  result: Omit<DestAnswer, "destination">;
}
