// The size stats of the OTel Arrow receiver and destinations.

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type ArrowSizeRow = Schemas["arrow.SizeRow"];

// ArrowStreams are the open and the refused streams of the receiver.
export type ArrowStreams = Schemas["arrow.StreamReport"];

export interface ArrowReport {
  rows: ArrowSizeRow[];
  streams: ArrowStreams;
}
