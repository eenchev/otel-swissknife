// The batching of a destination, and the batches it sent.
import type { DestAnswer, Signal } from "./types";

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type Batch = Schemas["config.Batch"];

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
