// The status of distributed ingestion (GET /ingest).

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type IngestStatus = Schemas["ingest.Status"];
