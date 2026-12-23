// Shapes of the JSON the proxy's API returns (internal/api).
import type { Batch, BatchInfo } from "./batchTypes";
import type { StepStatus } from "./processors";
import type { CORS, ReceiverSecurity } from "./receiverTypes";
import type { ChartEvent, ChartStats, Histogram, HistoryPoint } from "./chartTypes";
import type { LoadBalance } from "./destTypes";

import type { components } from "./api.gen";

type Schemas = components["schemas"];
export type { ChartEvent, Histogram, HistoryPoint } from "./chartTypes";
export type { LoadBalance } from "./destTypes";

export const SIGNALS = ["traces", "metrics", "logs", "profiles"] as const;
export type Signal = (typeof SIGNALS)[number];
export const SIGNAL_TITLES: Record<Signal, string> = {
  traces: "Traces",
  metrics: "Metrics",
  logs: "Logs",
  profiles: "Profiles",
};

export function isSignal(s: string): s is Signal {
  return (SIGNALS as readonly string[]).includes(s);
}

export type Attrs = Record<string, unknown>;

export interface SignalSummary {
  signal: Signal;
  item_noun: string;
  last_seen?: string;
  items_per_sec: number;
  requests_per_sec: number;
  items: number;
  error_items: number;
  rejected: number;
  bytes: number;
  history: HistoryPoint[];
}

export type Count = Schemas["stats.Count"];

export interface SignalDetail extends SignalSummary, ChartStats {
  bytes_per_sec: number;
  requests: number;
  by_transport: Record<string, number>;
  top_names: Count[];
  top_services: Count[];
  types: Count[];
  events: ChartEvent[];
  destinations?: DestFailed[]; // sent and failed items per destination, last 5 minutes
  range_items?: number; // the items of a longer range, from the stats history
}

export interface AttrStat {
  key: string;
  count: number;
  values: Count[];
}

export interface AttrStats {
  resource: AttrStat[];
  item: AttrStat[];
}

interface Listener {
  listen: string;
  max_request_size: string;
  // max_streams is the limit of open OTel Arrow streams (Arrow only; -1 is no limit).
  max_streams?: number;
  enabled?: boolean;
  cors?: CORS;
}

export interface ReceiverStatus {
  kind: string;
  running: boolean;
  address?: string;
  error?: string;
  config: Listener;
  security?: ReceiverSecurity;
  kafka?: KafkaReceiver;
}

export interface Kafka {
  brokers: string[];
  topics: { traces?: string; metrics?: string; logs?: string; profiles?: string; all?: string };
  encoding: string;
  client_id?: string;
  tls?: object;
  sasl?: { mechanism: string; username: string; password: string };
}

export interface KafkaReceiver extends Kafka {
  enabled?: boolean;
  group_id: string;
  initial_offset: string;
}

export interface DestConfig {
  name: string;
  type?: string;
  endpoint: string;
  protocol: string;
  signals: Signal[];
  primary: boolean;
  enabled?: boolean;
  tls: { insecure?: boolean; insecure_skip_verify?: boolean };
  headers: Record<string, string>;
  forward_headers: string[] | string;
  compression: string;
  timeout: string;
  queue: { size: number; workers: number };
  retry: {
    enabled: boolean | null;
    initial_interval?: string;
    max_interval?: string;
    max_elapsed_time?: string;
  };
  load_balance?: LoadBalance;
  faults?: Faults;
  kafka?: Kafka;
  batch?: Batch;
}

export type Faults = Schemas["config.Faults"];

export interface DestStatus {
  config: DestConfig;
  health: string;
  backends?: string[];
  last_error?: string;
  last_error_at?: string;
  sent_requests: number;
  sent_items: number;
  failed_requests: number;
  rejected_items: number;
  dropped_requests: number;
  retries: number;
  queue_depth: number;
  queue_capacity: number;
  avg_latency_ms: number;
  batches?: number;
  histograms?: DestHistograms;
}

interface DestHistograms {
  latency_seconds: Histogram;
  payload_bytes: Histogram;
  batch_items: Histogram;
}

export type Rule = Schemas["capture.Rule"];

export interface Sampling {
  mode?: string;
  percent?: number | string;
  per_second?: number | string;
  burst?: number | string;
  key?: string;
  max_per_key?: number | string;
  window?: string;
  max_items_per_request?: number | string;
}

export interface CaptureSpec {
  id?: string;
  name: string;
  signal: Signal;
  match: Rule[];
  any: Rule[];
  limits: { max_items?: number; stop_when_full?: boolean };
  sampling?: Sampling;
  persist?: boolean;
}

// Imported tells where the items of an imported capture come from.
export type Imported = Schemas["capture.Imported"];

export interface CaptureInfo extends Omit<CaptureSpec, "match" | "any"> {
  id: string;
  // The API leaves out an empty group.
  match?: Rule[];
  any?: Rule[];
  newest?: string; // the capture time of the newest item
  imported?: Imported;
  tail: boolean;
  paused: boolean;
  matched: number;
  buffered: number;
  capacity: number;
  kept_ratio: number;
}

export interface Overview {
  mode: "primary" | "async";
  role?: string; // the runtime role of the process (docs/roles.md)
  signals: SignalSummary[];
  destinations: DestStatus[];
  receivers: ReceiverStatus[];
  captures: CaptureInfo[];
}

export interface DestAnswer {
  destination: string;
  state: string;
  code?: string;
  latency_ms?: number;
  attempts: number;
  rejected?: number;
  error?: string;
  batch?: BatchInfo;
}

export interface RequestInfo {
  id: number;
  signal: Signal;
  received: string;
  transport: string;
  peer?: string;
  user_agent?: string;
  items: number;
  bytes: number;
  status: string;
  destinations: DestAnswer[];
  headers?: Record<string, string>;
  source?: RequestSource;
}

/** RequestSource is where a distributed ingestor admitted the request (flow.Source). */
export interface RequestSource {
  event_id: string;
  tenant_id?: string;
  ingestor_id: string;
  boot_id?: string;
  request_id?: string;
  protocol?: string;
  transport?: string;
  encoding?: string;
}

export interface CapturedItem {
  seq: number;
  signal: Signal;
  captured: string;
  service?: string;
  name: string;
  type: string;
  error?: boolean;
  trace_id?: string;
  exemplar_trace_ids?: string[];
  item: Attrs;
  resource: Attrs;
  scope: { name?: string; version?: string; attributes?: Attrs };
  request?: RequestInfo;
}

/** Feed is how fast the items of a query come in (capture.Feed). */
export interface Feed {
  rate: number;
  rate_limit: number;
  notes?: string[] | null;
  /** raw_horizon: older items expired (the raw retention). */
  raw_horizon?: string;
}

export interface ItemPage extends Feed {
  items: CapturedItem[];
  total: number;
  next_before?: number;
}

/** ItemRow is the short form of an item for the list (capture.Row). */
export interface ItemRow {
  seq: number;
  signal: Signal;
  captured: string;
  service?: string;
  name: string;
  type: string;
  error?: boolean;
  trace_id?: string;
  status: string;
  item: Attrs;
}

export interface RowPage extends Feed {
  items: ItemRow[] | null;
  total: number;
  next_before?: number;
}

/** StreamMsg is one event of the item stream (api.streamMsg). */
export interface StreamMsg extends Feed {
  reset: boolean;
  items: ItemRow[] | null;
  skipped?: boolean;
  next_before?: number;
  updates?: { seq: number; status: string }[] | null;
  total: number;
  fast: boolean;
}

export type ItemGroup = Schemas["capture.Group"];
export type ItemGroups = Schemas["capture.Groups"];

export interface Meta {
  fields: string[];
  ops: string[];
  types: string[];
  // persist is true when a capture store (file, SQLite or S3) is set.
  persist?: boolean;
}

export interface ComposeLoad {
  signal: Signal;
  otlp: string;
  items?: number;
}

export type Attempt = Schemas["compose.Attempt"];

export interface SendResult {
  id: number;
  at: string;
  origin: string;
  signal: Signal;
  items: number;
  bytes: number;
  route: string;
  target: string;
  protocol?: string;
  url?: string;
  attempts: Attempt[];
  headers?: Record<string, string>;
  reproduce?: string;
  body: string;
  items_in?: number; // before the custom steps
  steps?: StepStatus[];
}

interface DiffLine {
  op: " " | "+" | "-";
  text: string;
}

export interface ConfigFile {
  path: string;
  writable: boolean;
  reason?: string;
  changed_on_disk: boolean;
  modified: boolean;
  autosave: boolean;
  autosave_error?: string;
  diff: DiffLine[];
}

export interface CheckIssue {
  rule: string;
  level: "error" | "warning" | "limit";
  where: string;
  subject: string;
  detail: string;
  example: string;
  services: string[];
  /** cause is the attribute that makes the most series (too_many_series). */
  cause?: string;
  max?: number;
  count: number;
  first_seen: string;
  last_seen: string;
}

export type Limits = Schemas["config.Limits"];

export interface CheckReport {
  /** reset_at is the clear of Main, if any. */
  reset_at?: string;
  issues: CheckIssue[];
  checked: number;
  overflow: number;
}

export interface CardMetric {
  name: string;
  type: string;
  points: number;
  series: number;
  series_capped: boolean;
  attributes: number;
  last_seen: string;
}

export interface CardOverview {
  /** reset_at is the clear of Main, if any. */
  reset_at?: string;
  metrics: CardMetric[];
  dropped: number;
  since: string;
}

export interface CardAttribute {
  key: string;
  resource: boolean;
  distinct: number;
  capped: boolean;
  top: { value: string; points: number }[];
}

export interface CardDetail extends CardMetric {
  keys: CardAttribute[];
}

export interface TLSInfo {
  version: string;
  cipher: string;
  server_name: string;
  alpn?: string;
  client_cert_requested: boolean;
  client_cert_sent: boolean;
  chain: {
    subject: string;
    issuer: string;
    dns_names?: string[];
    not_before: string;
    not_after: string;
  }[];
}

export interface ConnStep {
  name: string;
  target: string;
  status: "ok" | "warn" | "fail" | "skip";
  ms: number;
  detail?: string;
  hint?: string;
  tls?: TLSInfo;
}

export interface ConnReport {
  destination: string;
  ok: boolean;
  steps: ConnStep[];
}

// A replay of a capture (POST /api/v1/replays).
export type ReplaySpec = Schemas["replay.Spec"];

export interface ReplayStatus {
  id: string;
  /** On Main: the ingestor that runs the replay. */
  ingestor?: string;
  spec: ReplaySpec;
  signal: Signal;
  state: "running" | "done" | "stopped" | "failed";
  started: string;
  finished?: string;
  total: number;
  pass: number;
  requests: number;
  items: number;
  errors: number;
  error?: string;
}

/** DestFailed is the items sent to one destination and the items it failed, over the chart window. */
export type DestFailed = Schemas["stats.DestFailed"];
