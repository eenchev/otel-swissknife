// Shapes of destination settings (internal/config).

import type { components } from "./api.gen";

type Schemas = components["schemas"];

/** LoadBalance spreads a destination over several backends. */
export type LoadBalance = Schemas["config.LoadBalance"];
