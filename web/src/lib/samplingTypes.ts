// Types of the sampling API: the simulator and the forwarding sampler.
export interface ForwardSampling {
  head?: { sampling_percentage: number; hash_salt?: string } | null;
  tail?: { decision_wait: string; num_traces?: number; policies_yaml: string } | null;
  stats?: {
    head_kept_spans: number;
    head_dropped_spans: number;
    tail_kept_traces: number;
    tail_dropped_traces: number;
    tail_kept_spans: number;
    tail_dropped_spans: number;
    tail_buffered: number;
  };
}

export interface SamplingReport {
  traces: number;
  spans: number;
  sampled_traces: number;
  sampled_spans: number;
  policies: { name: string; type: string; decisions: Record<string, number> }[];
  warnings: string[];
  items: {
    trace_id: string;
    service: string;
    root: string;
    spans: number;
    duration_ms: number;
    sampled: boolean;
    partial: boolean;
    decisions: string[];
  }[];
}
