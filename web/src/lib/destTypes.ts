// Shapes of destination settings (internal/config).

/** LoadBalance spreads a destination over several backends. */
export interface LoadBalance {
  routing: string;
  endpoints?: string[];
  dns?: string;
  // dns_interval is how often the DNS name is resolved again, such as "30s".
  dns_interval?: string;
}
