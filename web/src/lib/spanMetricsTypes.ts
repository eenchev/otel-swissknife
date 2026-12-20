// Types of the span-metrics preview (POST /api/v1/traces/spanmetrics).

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type SpanMetricsDimension = Schemas["spanmetrics.Dimension"];

export type SpanMetricsSettings = Schemas["spanmetrics.Settings"];

export type SpanMetricsExp = Schemas["spanmetrics.ExpHistogram"];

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
