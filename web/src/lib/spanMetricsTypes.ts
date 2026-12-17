// Types of the span-metrics preview (POST /api/v1/traces/spanmetrics).

export interface SpanMetricsDimension {
  name: string;
  default?: string;
}

export interface SpanMetricsSettings {
  namespace?: string;
  dimensions?: SpanMetricsDimension[];
  exclude_dimensions?: string[];
  histogram: {
    type?: "explicit" | "exponential";
    unit?: "ms" | "s";
    buckets?: number[];
    max_size?: number;
  };
  resource_metrics_key_attributes?: string[];
}

export interface SpanMetricsExp {
  scale: number;
  zero_count: number;
  offset: number;
  counts: number[] | null;
}

export interface SpanMetricsSeries {
  values: (string | null)[];
  resources: number;
  calls: number;
  errors: number;
  error_rate: number;
  sum: number;
  p50: number;
  p95: number;
  p99: number;
  bucket_counts?: number[];
  exponential?: SpanMetricsExp;
}

export interface SpanMetricsResult {
  calls_metric: string;
  duration_metric: string;
  unit: "ms" | "s";
  histogram_type: "explicit" | "exponential";
  dimensions: string[];
  bounds?: number[];
  spans: number;
  calls: number;
  errors: number;
  series_count: number;
  time_series: number;
  series: SpanMetricsSeries[];
  truncated?: boolean;
  warnings?: string[];
  yaml: string;
}
