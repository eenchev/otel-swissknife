// Types of the span-metrics preview (POST /api/v1/traces/spanmetrics).

export interface SpanMetricsDimension {
  name?: string;
  default?: string;
  glob?: string;
}

export interface SpanMetricsSettings {
  namespace?: string;
  dimensions?: SpanMetricsDimension[];
  calls_dimensions?: SpanMetricsDimension[];
  exclude_dimensions?: string[];
  histogram: {
    disable?: boolean;
    type?: "explicit" | "exponential";
    unit?: "ms" | "s";
    buckets?: number[];
    max_size?: number;
    dimensions?: SpanMetricsDimension[];
    self_time?: boolean;
  };
  events?: { enabled: boolean; dimensions?: SpanMetricsDimension[] };
  exemplars?: { enabled: boolean; max_per_data_point?: number };
  resource_metrics_key_attributes?: string[];
  include_instrumentation_scope?: string[];
  aggregation_cardinality_limit?: number;
  add_resource_attributes?: boolean;
  enable_metrics_sampling_method?: boolean;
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
  exemplars?: { trace_id: string; span_id: string; value: number }[];
  /** The series otel.metric.overflow=true, after the cardinality limit. */
  overflow?: boolean;
}

/** The series of one more metric: duration, self time or events. */
export interface SpanMetricsTable {
  metric: string;
  dimensions: string[];
  series_count: number;
  time_series: number;
  series: SpanMetricsSeries[];
  truncated?: boolean;
}

export interface SpanMetricsResult {
  calls_metric: string;
  duration_metric?: string;
  unit: "ms" | "s";
  histogram_type: "explicit" | "exponential";
  dimensions: string[];
  bounds?: number[];
  spans: number;
  skipped?: number;
  calls: number;
  errors: number;
  series_count: number;
  time_series: number;
  series: SpanMetricsSeries[];
  truncated?: boolean;
  duration?: SpanMetricsTable;
  self_time?: SpanMetricsTable;
  events?: SpanMetricsTable;
  warnings?: string[];
  yaml: string;
}
