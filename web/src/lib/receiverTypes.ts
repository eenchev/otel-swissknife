// Shapes of the receiver security and CORS (internal/receiver, internal/config).

/** ReceiverSecurity tells how a receiver protects itself. It has no secret. */
export interface ReceiverSecurity {
  tls: boolean;
  mtls: boolean;
  tokens: number;
}

/** CORS lets browser apps send to the OTLP/HTTP receiver. */
export interface CORS {
  allowed_origins: string[];
  allowed_headers?: string[];
  max_age?: number;
}
