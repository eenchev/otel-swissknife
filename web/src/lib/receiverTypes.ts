// Shapes of the receiver security and CORS (internal/receiver, internal/config).

import type { components } from "./api.gen";

type Schemas = components["schemas"];

/** ReceiverSecurity tells how a receiver protects itself. It has no secret. */
export type ReceiverSecurity = Schemas["receiver.Security"];

/** CORS lets browser apps send to the OTLP/HTTP receiver. */
export type CORS = Schemas["config.CORS"];
