package mcpserver

import (
	"encoding/json"
	"net/http"
)

// The tools: each one is one call to the proxy's API. A tool's arguments
// fill the path, the query or the JSON body of the call.

// Common argument names.
const (
	argBody    = "body"
	argAction  = "action"
	argSignal  = "signal"
	argLimit   = "limit"
	argName    = "name"
	argCapture = "capture"
	argSource  = "source"
	argKind    = "kind"
)

const descSignal = "The signal."

// Where an argument goes.
const (
	inPath  = "path"
	inQuery = "query"
	inBody  = "body"  // a field of the JSON body
	inWhole = "whole" // the whole JSON body (an object)
	inLocal = "local" // used by the tool's pick function, not sent
)

// JSON schema types of the arguments.
const (
	tString = "string"
	tInt    = "integer"
	tBool   = "boolean"
	tObject = "object"
	tArray  = "array"
)

type param struct {
	name, typ, in, desc string
	enum                []string
	required            bool
	// items is the type of the entries of an array; empty is string.
	items string
}

type tool struct {
	name, title, desc string
	// write is true for a tool that changes the proxy; read_only removes it.
	write bool
	// destructive marks a write that removes data or stops a flow.
	destructive bool
	// network marks a tool that connects to systems outside the proxy.
	network bool
	// root marks a path outside /api/v1, such as /readyz. Its JSON answer
	// is the result also with an error status.
	root   bool
	method string
	path   string // with {name} for path arguments
	params []param
	// pick, when set, makes the tool's answer from the API's answer.
	pick func(answer json.RawMessage, args map[string]any) (json.RawMessage, error)
}

// sources are the places that capture items come from.
var sources = []string{"memory", "store"}

var signals = []string{"traces", "metrics", "logs", "profiles"}

// ottlSignals are the signals that OTTL transforms and filters work on.
var ottlSignals = []string{"traces", "metrics", "logs"}

func signalParam() param {
	return param{name: argSignal, typ: tString, in: inPath, enum: signals, required: true, desc: descSignal}
}

// signalQuery is an optional signal filter.
func signalQuery() param {
	return param{name: argSignal, typ: tString, in: inQuery, enum: signals, desc: "Only this signal."}
}

func idParam(desc string) param {
	return param{name: "id", typ: tString, in: inPath, required: true, desc: desc}
}

func nameParam() param {
	return param{name: "name", typ: tString, in: inPath, required: true, desc: "The destination name."}
}

// bodyParam is an object that is the whole JSON body.
func bodyParam(desc string) param {
	return param{name: argBody, typ: tObject, in: inWhole, required: true, desc: desc}
}

// itemStatuses are the backend answers that an item filter takes.
var itemStatuses = []string{"ok", "error", "pending", "partial", "none", "unknown"}

// itemParams are the parameters of the item lists.
func itemParams() []param {
	return []param{
		idParam("The capture id."),
		{name: argLimit, typ: tInt, in: inQuery, desc: "The maximum number of items (default 100, at most 1000)."},
		{name: "q", typ: tString, in: inQuery, desc: "Only items whose text contains this."},
		{name: "trace_id", typ: tString, in: inQuery, desc: "Only items of this trace (hex)."},
		{name: "service", typ: tString, in: inQuery, desc: "Only items of this service (exact, any case)."},
		{name: argName, typ: tString, in: inQuery, desc: "Only items with this name (exact, any case)."},
		{name: "status", typ: tString, in: inQuery, enum: itemStatuses, desc: "Only items with this backend answer."},
		{name: "errors", typ: tBool, in: inQuery, desc: "Only items with an error status."},
		{name: "from", typ: tString, in: inQuery, desc: "Only items captured at or after this time (RFC 3339)."},
		{name: "to", typ: tString, in: inQuery, desc: "Only items captured at or before this time (RFC 3339)."},
		{name: "before", typ: tInt, in: inQuery, desc: "Only items with a sequence number below this (next_before pages)."},
		{name: "after", typ: tInt, in: inQuery, desc: "Only items with a sequence number above this (new items)."},
	}
}

func limitParam() param {
	return param{name: argLimit, typ: tInt, in: inQuery, desc: "The maximum number of entries (default 100)."}
}

// diffSideDesc describes one side of diff_captures.
const diffSideDesc = "An object: capture (a capture id, or a live tail such as tail-traces), source (memory or " +
	"store), from and to (RFC 3339 times; empty is no limit)."

var readTools = []tool{
	apiSchemaTool,
	{
		name: "get_overview", title: "Traffic overview", method: http.MethodGet, path: "/stats/overview",
		desc: "Counts and rates of requests and items for each signal, the receivers and the destinations. " +
			"Start here to see what passes through the proxy.",
	},
	{
		name: "get_signal_stats", title: "Signal statistics", method: http.MethodGet, path: "/stats/{signal}",
		desc: "Statistics of one signal: rates, sizes, errors, by transport and by service, a 5-minute " +
			"per-second history (items, errors, failed, rejected), the p95 send latency, the items sent " +
			"to and failed by each destination (failed % = failed / items, total = sums) and events " +
			"(config reloads, faults on or off, destinations down or up).",
		params: []param{
			signalParam(),
			{name: "top", typ: tInt, in: inQuery, desc: "The length of each top list. Default 20."},
		},
	},
	{
		name: "get_stats_history", title: "Stats history", method: http.MethodGet, path: "/stats/{signal}/history",
		desc: "The stats history of a signal, kept after the raw items expire: one point per step (counts are " +
			"step totals), the range totals (items, errors, failed, p95 latency, span duration, per destination, " +
			"events) and the top services, names, flows and metric series. raw_horizon: the oldest raw item time. " +
			"On Main: the sums of the ingestors (instances); missing: ingestors not read.",
		params: []param{
			signalParam(),
			{name: "range", typ: tString, in: inQuery, desc: "How far back from now, for example 1h, 24h or 7d. Default 1h."},
			{name: "from", typ: tString, in: inQuery, desc: "The start, an RFC 3339 time. Wins over range."},
			{name: "to", typ: tString, in: inQuery, desc: "The end, an RFC 3339 time. Default now."},
			{name: "step", typ: tString, in: inQuery, desc: "A configured step, for example 1m or 1h. Default: the " +
				"smallest step that keeps the range and gives at most 1500 points."},
			{name: "top", typ: tInt, in: inQuery, desc: "The length of each top list. Default 20."},
			{name: "instance", typ: tString, in: inQuery, desc: "Main only: the id of one ingestor. Default: the sum " +
				"of all ingestors."},
		},
	},
	{
		name: "get_attribute_stats", title: "Attribute statistics",
		method: http.MethodGet, path: "/stats/{signal}/attributes",
		desc:   "The attribute keys seen in one signal, with counts and example values.",
		params: []param{signalParam()},
	},
	{
		name: "list_requests", title: "Recent requests", method: http.MethodGet, path: "/requests/{signal}",
		desc: "The most recent export requests of a signal, with the client, the size and the answer of each " +
			"destination.",
		params: []param{signalParam(), limitParam(), {
			name: "status", typ: tString, in: inQuery,
			desc: "Only requests with this outcome, for example error or partial.",
		}},
	},
	{
		name: "list_receivers", title: "Receivers", method: http.MethodGet, path: "/receivers",
		desc:   "The receivers (gRPC, HTTP, Kafka and others), their addresses and state.",
		params: []param{instanceOfPipeline()},
	},
	{
		name: "list_destinations", title: "Destinations", method: http.MethodGet, path: "/destinations",
		desc:   "The destinations, their settings (secrets are redacted), state, counters and the answer mode.",
		params: []param{instanceOfPipeline()},
	},
	{
		name: "get_destination_batches", title: "Destination batches", method: http.MethodGet,
		path: "/destinations/{name}/batches",
		desc: "The recent batches of a destination that batches, newest first: the request ids in each batch, " +
			"its size and the backend's answer to it. Each request record also shows its batch.",
		params: []param{nameParam(), instanceOfDest()},
	},
	{
		name: "list_captures", title: "Captures", method: http.MethodGet, path: "/captures",
		desc: "The capture sessions: the live tail of each signal and the capture filters, with their counts.",
		params: []param{{
			name: argSignal, typ: tString, in: inQuery, enum: signals, desc: "Only the captures of this signal.",
		}},
	},
	{
		name: "get_storage", title: "Storage", method: http.MethodGet, path: "/storage",
		desc: "What the store holds: type (file, sqlite, s3, memory), encryption, the writer identity " +
			"(tenant_id, ingestor_id, boot_id), per capture and per partition (ingestor and boot) the items, " +
			"segments, bytes and oldest and newest item time, " +
			"the raw retention (max_age, max_size, horizon) and each level of the stats history (step, keep, bytes, " +
			"oldest row).",
	},
	{
		name: "get_capture_items", title: "Captured items", method: http.MethodGet, path: "/captures/{id}/items",
		desc: "Items (spans, metric data points, log records or profiles) of a capture, newest first. The id of the live " +
			"tail is tail-<signal>, for example tail-traces. The answer has rate (items/s that match, without the time " +
			"and seq bounds), rate_limit and notes; when the feed is too fast, add filters or page with before and after.",
		params: itemParams(),
	},
	{
		name: "get_capture_rows", title: "Captured items as rows", method: http.MethodGet, path: "/captures/{id}/rows",
		desc: "Like get_capture_items, but each item is a short row (seq, time, service, name, type, status and a few " +
			"item fields). Much smaller: use it to scan many items, then get_capture_item for one.",
		params: itemParams(),
	},
	{
		name: "get_capture_groups", title: "Recent item groups", method: http.MethodGet, path: "/captures/{id}/groups",
		desc: "The recent items (last minute) of a capture counted by service and name, largest first, with items/s " +
			"and errors per group. Use it to find a filter for a fast feed.",
		params: []param{
			idParam("The capture id."), limitParam(),
			{name: "q", typ: tString, in: inQuery, desc: "Only items whose text contains this."},
			{name: "trace_id", typ: tString, in: inQuery, desc: "Only items of this trace (hex)."},
			{name: "service", typ: tString, in: inQuery, desc: "Only items of this service (exact, any case)."},
			{name: argName, typ: tString, in: inQuery, desc: "Only items with this name (exact, any case)."},
			{name: "status", typ: tString, in: inQuery, enum: itemStatuses, desc: "Only items with this backend answer."},
			{name: "errors", typ: tBool, in: inQuery, desc: "Only items with an error status."},
		},
	},
	{
		name: "get_capture_item", title: "One captured item", method: http.MethodGet, path: "/captures/{id}/items/{seq}",
		desc: "One captured item with its resource, scope, attributes and the request it came in.",
		params: []param{
			idParam("The capture id."),
			{name: "seq", typ: tInt, in: inPath, required: true, desc: "The sequence number of the item."},
		},
	},
	{
		name: "get_capture_bundle", title: "Capture bundle", method: http.MethodGet, path: "/captures/{id}/bundle",
		desc: "A capture bundle: the items of a capture with their requests, the filter, the counters and summary " +
			"stats, as one JSON document for a bug report. Sensitive values are masked by default. Another proxy " +
			"shows it again with import_capture_bundle.",
		params: []param{
			idParam("The capture id."),
			{name: "redact", typ: tBool, in: inQuery, desc: "false keeps the values as they are (default true)."},
			{name: "keys", typ: tString, in: inQuery, desc: "More attribute keys to mask, comma-separated."},
			{name: argLimit, typ: tInt, in: inQuery, desc: "Only the newest items (default all)."},
		},
	},
	{
		name: "get_trace", title: "Trace", method: http.MethodGet, path: "/traces/{traceId}",
		desc: "All captured spans of one trace, with the related logs.",
		params: []param{{
			name: "traceId", typ: tString, in: inPath, required: true, desc: "The trace id (32 hex characters).",
		}},
	},
	{
		name: "get_profile_functions", title: "Profile functions", method: http.MethodGet, path: "/profiles/functions",
		desc: "The functions of the captured profiles of one sample type, highest self value first. self is the " +
			"value of the samples where the function is the leaf frame, total the value of the samples with the " +
			"function anywhere in the stack. Use it to find the hot functions.",
		params: []param{
			{name: argCapture, typ: tString, in: inQuery, desc: "The capture id; empty means tail-profiles."},
			{
				name: "sample_type", typ: tString, in: inQuery,
				desc: "The sample type and unit, for example cpu/nanoseconds. Empty: the most common one.",
			},
			limitParam(),
		},
	},
	{
		name: "get_profile_flame", title: "Profile flame graph", method: http.MethodGet, path: "/profiles/flame",
		desc: "The stacks of the captured profiles of one sample type, merged into a tree from the root to the " +
			"leaf frames (a flame graph). Each node has its self and total value. Use it to find the hot call paths.",
		params: []param{
			{name: argCapture, typ: tString, in: inQuery, desc: "The capture id; empty means tail-profiles."},
			{
				name: "sample_type", typ: tString, in: inQuery,
				desc: "The sample type and unit, for example cpu/nanoseconds. Empty: the most common one.",
			},
			{name: "seq", typ: tInt, in: inQuery, desc: "The seq of one captured item; empty means all items."},
		},
	},
	{
		name: "get_cardinality", title: "Metric cardinality", method: http.MethodGet, path: "/cardinality",
		desc: "The metrics with the most time series, and the labels that make them.",
	},
	{
		name: "get_checks", title: "Schema and limit checks", method: http.MethodGet, path: "/checks",
		desc: "The problems that the checks found, in one signal or in all: schema problems (for example " +
			"missing service.name) and data over a backend limit (level \"limit\", with the largest value seen in max). " +
			"The rule too_many_series has the attribute with the most values in cause.",
		params: []param{signalQuery()},
	},
	{
		name: "simulate_tail_sampling", title: "Simulate tail sampling", method: http.MethodPost,
		path: "/sampling/simulate",
		desc: "Run Collector tail_sampling policies on captured traces and tell which traces the Collector " +
			"would keep, with the decision of each policy. policies is YAML: a Collector config, a tail_sampling " +
			"processor or a list of policies. rate_limiting, bytes_limiting and composite are not simulated.",
		params: []param{
			{name: "policies", typ: tString, in: inBody, required: true, desc: "The policies as YAML."},
			{name: argCapture, typ: tString, in: inBody, desc: "The capture id; empty means tail-traces."},
			{name: "only", typ: tString, in: inBody, enum: []string{"sampled", "not_sampled"}, desc: "List only these."},
			{name: argLimit, typ: tInt, in: inBody, desc: "The most traces to list (default 200)."},
		},
	},
	{
		name: "get_pipeline_draft", title: "Get pipeline draft", method: http.MethodGet,
		path: "/pipeline/simulate/draft",
		desc: "Get the live pipeline (processors, sampling, destinations without credentials, limits, and resolve: " +
			"the backends that live DNS load balancers have now) as YAML, to change and pass to simulate_pipeline as " +
			"the draft.",
		params: []param{instanceOfPipeline()},
	},
	{
		name: "simulate_pipeline", title: "Simulate pipeline", method: http.MethodPost,
		path: "/pipeline/simulate",
		desc: "Run captured items through the live pipeline and a draft pipeline, in memory: transforms and " +
			"filters, head and tail sampling, routing, load balancing (DNS via resolve), batching, queue and " +
			"retries (answers from faults or the capture) and backend limits. Nothing is " +
			"sent. Gives per-stage counts with the reasons, and what each destination would get. Deterministic.",
		params: []param{
			{name: "draft", typ: tString, in: inBody, desc: "YAML with any of processors, sampling, destinations, " +
				"limits, resolve (DNS name to backends); a missing section is the live one. Empty compares the " +
				"live pipeline with itself."},
			{name: argCapture, typ: tString, in: inBody, desc: "The capture id; empty means all live tails."},
			instanceOfPipeline(),
		},
	},
	{
		name: "preview_span_metrics", title: "Preview span metrics", method: http.MethodPost,
		path: "/traces/spanmetrics",
		desc: "Preview the metrics that the Collector spanmetrics connector (v0.167) derives from captured " +
			"spans: one row per series with calls, errors, p50/p95/p99, exemplars; the duration, " +
			"duration_self_time and events tables; series counts and the connector YAML.",
		params: []param{
			{name: argCapture, typ: tString, in: inBody, desc: "The traces capture id; empty means tail-traces."},
			{name: argSource, typ: tString, in: inBody, enum: sources, desc: "Default memory."},
			{name: "from", typ: tString, in: inBody, desc: "Only spans captured at or after this RFC 3339 time."},
			{name: "to", typ: tString, in: inBody, desc: "Only spans captured before this RFC 3339 time."},
			{name: "settings", typ: tObject, in: inBody, desc: "The connector settings: namespace, dimensions " +
				"[{name, default} or {glob}], calls_dimensions, exclude_dimensions, histogram {disable, type: " +
				"explicit|exponential, unit: ms|s, buckets (in the unit), max_size, dimensions, self_time}, events " +
				"{enabled, dimensions}, exemplars {enabled, max_per_data_point}, resource_metrics_key_attributes, " +
				"include_instrumentation_scope [scope names], aggregation_cardinality_limit (series per metric and " +
				"resource; more go to otel.metric.overflow=true), add_resource_attributes, enable_metrics_sampling_method."},
			{name: argLimit, typ: tInt, in: inBody, desc: "The most series rows (default 200)."},
		},
	},
	{
		name: "get_sampling", title: "Forwarding sampling", method: http.MethodGet, path: "/sampling",
		desc:   "The head and tail sampling of the forwarded traces, with counters. null means off.",
		params: []param{instanceOfPipeline()},
	},
	{
		name: "get_clock_skew", title: "Clock skew", method: http.MethodGet, path: "/clockskew",
		desc: "The services whose clocks do not agree with the proxy: items from the future (status ahead) or much " +
			"older than their arrival (status late), with the offsets in milliseconds (receive time minus item time).",
		params: []param{signalQuery()},
	},
	{
		name: "get_pipeline_map", title: "Pipeline map", method: http.MethodGet, path: "/map",
		desc: "The live map of the data flows: which service sends which signal through which sender (peer host and " +
			"user agent) to which receiver, with items, requests and if the flow is active (an item in the last " +
			"minute); the pipeline of each signal, with the items that each step (transform, filter, sampling) " +
			"kept and dropped; and the destinations with their health, counters and own steps.",
		params: []param{signalQuery()},
	},
	{
		name: "get_duplicates", title: "Duplicates", method: http.MethodGet, path: "/duplicates",
		desc: "The services that send the same spans, log records or data points more than one time in the " +
			"window (double exporters, retries, loops). same_request counts duplicates inside one request.",
		params: []param{signalQuery()},
	},
	{
		name: "get_arrow_sizes", title: "OTel Arrow sizes", method: http.MethodGet, path: "/arrow",
		desc: "The payload sizes of the OTel Arrow receiver and destinations: for each side, destination and " +
			"signal, the Arrow bytes and the OTLP protobuf bytes of the same data, and the ratio OTLP / Arrow. " +
			"Also the open receiver streams, their limit and the streams refused at the limit.",
		params: []param{signalQuery()},
	},
	{
		name: "list_opamp_agents", title: "OpAMP agents", method: http.MethodGet, path: "/opamp/agents",
		desc: "The Collectors and SDKs that connect to the proxy's OpAMP server (opamp.server.listen): instance id, " +
			"service name and version, host, OS, capabilities, health, connected or not, last seen and the status " +
			"of the last remote config. enabled is false when the OpAMP server is off.",
	},
	{
		name: "get_opamp_agent", title: "OpAMP agent", method: http.MethodGet, path: "/opamp/agents/{id}",
		desc: "One OpAMP agent with its attributes, the health of each component, its effective config (YAML) " +
			"and the last remote config that the proxy sent.",
		params: []param{idParam("The instance id of the agent, from list_opamp_agents.")},
	},
	{
		name: "get_opamp_client", title: "OpAMP client", method: http.MethodGet, path: "/opamp/client",
		desc: "The state of the proxy as an agent of an OpAMP server (opamp.client): connected or not, the last " +
			"config that the server sent (config_status, config_error) and managed: the sections of the config " +
			"that the server manages. These sections are read-only: a tool that changes one gets an error. " +
			"Change them on the OpAMP server. enabled is false when the client is off.",
	},
	{
		name: "get_pii_findings", title: "PII findings", method: http.MethodGet, path: "/pii",
		desc: "Values that look like personal data or secrets, in one signal or in all (e-mail, card number, " +
			"token, a key such as password with a value), with masked examples. Redact one with redact_pii.",
		params: []param{signalQuery()},
	},
	{
		name: "get_limits", title: "Backend limits", method: http.MethodGet, path: "/limits",
		desc: "The backend limits that the checks look for. A missing key is off.",
	},
	{
		name: "get_processors", title: "Transforms and filters", method: http.MethodGet, path: "/processors",
		desc:   "The OTTL transform and filter steps of the pipeline, with their counters.",
		params: []param{instanceOfPipeline()},
	},
	{
		name: "get_settings", title: "Settings", method: http.MethodGet, path: "/settings",
		desc: "The settings of the proxy: the answer mode (response_mode) and the service attributes " +
			"(service_attributes).",
		params: []param{instanceOfPipeline()},
	},
	{
		name: "get_config_file", title: "Config file status", method: http.MethodGet, path: "/config/file",
		desc: "The config file: its path, if it can be written, and the difference between the running config " +
			"and the file.",
	},
	{
		name: "get_config_file_redacted", title: "Config file, secrets redacted", method: http.MethodGet,
		path: "/config/file/download",
		desc: "The config file as save_config would write it (with the UI changes, comments and ${env:} " +
			"references), with the secret values replaced by <redacted>. The answer has the YAML text.",
	},
	{
		name: "get_collector_config", title: "Collector config", method: http.MethodGet, path: "/collector-config",
		desc: "An OpenTelemetry Collector (contrib) config made from the live settings of the proxy: receivers, " +
			"OTTL transforms and filters, sampling, batching, exporters and one pipeline per signal. The answer " +
			"has the YAML, notes on settings without a Collector equivalent, and the lint findings. Header values " +
			"and passwords are ${env:NAME} placeholders.",
		params: []param{instanceOfPipeline()},
	},
	{
		name: "list_replays", title: "Replays", method: http.MethodGet, path: "/replays",
		desc:   "The replays of captures, newest first, with their progress.",
		params: []param{runInstance()},
	},
	{
		name: "list_loads", title: "Load tests", method: http.MethodGet, path: "/loads",
		desc:   "The load tests, newest first: sent requests, errors, actual rate and latency.",
		params: []param{runInstance()},
	},
	{
		name: "lint_collector_config", title: "Lint a Collector config", method: http.MethodPost, path: "/lint/collector",
		desc: "Check an OpenTelemetry Collector config (YAML). Gives errors (the Collector refuses it, or the " +
			"OTTL does not parse) and warnings (deprecated or removed syntax), with line and column. " +
			"With target, it also checks the config for one Collector release: components that the release " +
			"does not have, their stability, and options that the release does not accept. Validate adds " +
			"otelcol validate.",
		params: []param{
			{name: "config", typ: tString, in: inBody, required: true, desc: "The Collector config (YAML)."},
			{
				name: "target", typ: tObject, in: inBody,
				desc: "The release to check for: {distribution, version}, such as {\"distribution\": " +
					"\"otelcol-contrib\", \"version\": \"0.167.0\"}. See list_collector_targets.",
			},
			{
				name: "validate", typ: tBool, in: inBody,
				desc: "Also run otelcol validate of a real Collector binary: it finds unknown keys and bad " +
					"values of every component. The proxy must run with -otelcol-validate (see " +
					"list_collector_targets, field validate). Env refs stay text.",
			},
		},
	},
	{
		name: "list_collector_targets", title: "List Collector releases", method: http.MethodGet,
		path: "/lint/collector/targets",
		desc: "List the Collector distributions and releases (newest first) that lint_collector_config can " +
			"check a config for, and whether it can run otelcol validate (validate).",
	},
	{
		name: "lint_ottl", title: "Check OTTL", method: http.MethodPost, path: "/lint/ottl",
		desc: "Check OTTL statements (type transform) or conditions (type filter) for a signal and context. " +
			"Gives errors and warnings by line index.",
		params: []param{
			{
				name: "type", typ: tString, in: inBody, enum: []string{"transform", "filter"}, required: true,
				desc: "The step type.",
			},
			{name: argSignal, typ: tString, in: inBody, enum: ottlSignals, required: true, desc: descSignal},
			{name: "context", typ: tString, in: inBody, desc: "The OTTL context, such as span or datapoint. Empty: any."},
			{name: "exprs", typ: tArray, in: inBody, required: true, desc: "The statements or conditions."},
		},
	},
	{
		name: "preview_processors", title: "Test transforms", method: http.MethodPost, path: "/processors/preview",
		desc: "Run draft transform and filter steps on captured items, without a change to the pipeline. " +
			"The body is as for set_processors, with the capture to test on.",
		params: []param{bodyParam("The preview request.")},
	},
	{
		name: "diff_captures", title: "Compare captures", method: http.MethodPost, path: "/captures/diff",
		desc: "Compare two captures, or two time windows of one capture, of one signal. Gives the attribute keys " +
			"(resource, scope, item) that are missing in B or new in B, the names (span names, metrics, log " +
			"severities) and scopes that only one side has, and the changes of cardinality: distinct values per " +
			"key and series per metric, with the delta (B - A).",
		params: []param{
			{name: "a", typ: tObject, in: inBody, required: true, desc: diffSideDesc + " Side A, the baseline."},
			{name: "b", typ: tObject, in: inBody, required: true, desc: diffSideDesc + " Side B."},
			{name: argSignal, typ: tString, in: inBody, enum: signals, desc: "Check that both captures have this signal."},
		},
	},
	{
		name: "check_contract", title: "Check a contract", method: http.MethodPost, path: "/contracts/check",
		desc: "Check the items of a capture against a telemetry contract (YAML or JSON, version 1). A rule has " +
			"signal, when (filter rules), require, forbid, types, allow (key globs), expect (filter rules), " +
			"cardinality ({field, max, per}; field series), registry ({strict}: Weaver semconv checks) and " +
			"min_items. Gives pass, fail or skip per rule, with the violating items. See docs/contracts.md.",
		params: []param{
			{name: "contract", typ: tString, in: inBody, required: true, desc: "The contract file, as YAML or JSON text."},
			{
				name: "capture", typ: tString, in: inBody, required: true,
				desc: "A capture id, or a live tail such as tail-traces.",
			},
			{
				name: argSource, typ: tString, in: inBody, enum: sources,
				desc: "memory (the default) or store.",
			},
		},
	},
	{
		name: "get_contract_registry", title: "Get the contract registry", method: http.MethodGet,
		path: "/contracts/registry",
		desc: "Show the Weaver semantic convention registry that registry rules of check_contract use " +
			"(contracts.registries in the config): its paths and its numbers of attributes, metrics, events and spans.",
	},
	{
		name: "test_destination", title: "Test a destination", method: http.MethodPost, path: "/destinations/{name}/test",
		network: true,
		desc: "Check the connection to a destination step by step (DNS, TCP, TLS, authentication, OTLP), with " +
			"an explanation of each failure. On Main, an ingestor runs it (a command with an audit record).",
		params: []param{nameParam(), instanceOfDest()},
	},
}

var writeTools = []tool{
	{
		name: "create_capture", title: "Create a capture", write: true, method: http.MethodPost, path: "/captures",
		desc: "Make a capture filter that keeps the items that match, for example the spans of one service with " +
			"an error. Use list_captures to see the format of a spec.",
		params: []param{{
			name: argBody, typ: tObject, in: inWhole, required: true,
			desc: "The capture spec: id, signal, match rules, capacity, sampling, persist.",
		}},
	},
	{
		name: "update_capture", title: "Change a capture", write: true, method: http.MethodPut, path: "/captures/{id}",
		desc:   "Change the spec of a capture filter.",
		params: []param{idParam("The capture id."), bodyParam("The new spec.")},
	},
	{
		name: "capture_action", title: "Pause, resume or clear a capture", write: true,
		method: http.MethodPost, path: "/captures/{id}/{action}",
		desc: "Pause or resume a capture, or clear its items.",
		params: []param{idParam("The capture id."), {
			name: argAction, typ: tString, in: inPath, required: true,
			enum: []string{"pause", "resume", "clear"}, desc: "The action.",
		}},
	},
	{
		name: "delete_capture", title: "Delete a capture", write: true, destructive: true,
		method: http.MethodDelete, path: "/captures/{id}",
		desc:   "Delete a capture filter and its items (also from the store).",
		params: []param{idParam("The capture id.")},
	},
	{
		name: "import_capture_bundle", title: "Import a capture bundle", write: true,
		method: http.MethodPost, path: "/captures/import",
		desc: "Add a capture bundle (from get_capture_bundle or the UI) as a new paused capture, to see its items " +
			"again. The answer has the new capture and the stats of the bundle.",
		params: []param{bodyParam("The bundle, as get_capture_bundle returns it.")},
	},
	{
		name: "add_blackhole", title: "Add a black hole", write: true, method: http.MethodPost, path: "/destinations",
		desc: "Add a black hole destination, which accepts everything and sends nothing. Other destinations " +
			"come only from the config file.",
		params: []param{{
			name: argBody, typ: tObject, in: inWhole, required: true,
			desc: "The destination: name, type blackhole, signals, and faults to inject.",
		}, changedIngestor()},
	},
	{
		name: "update_destination", title: "Change a destination", write: true,
		method: http.MethodPut, path: "/destinations/{name}",
		desc: "Change the settings of a destination: signals, timeout, queue, retry (enabled, " +
			"initial_interval, max_interval, max_elapsed_time), compression, batch, faults, " +
			"load_balance.routing and load_balance.dns_interval. The endpoint, the backend list, " +
			"the DNS name and the credentials cannot change. Send the whole config: get it first with list_destinations.",
		params: []param{nameParam(), {
			name: argBody, typ: tObject, in: inWhole, required: true,
			desc: "The whole destination config.",
		}, changedIngestor()},
	},
	{
		name: "destination_action", title: "Enable or disable a destination", write: true, destructive: true,
		method: http.MethodPost, path: "/destinations/{name}/{action}",
		desc: "Enable or disable (pause) a destination.",
		params: []param{nameParam(), {
			name: argAction, typ: tString, in: inPath, required: true,
			enum: []string{"enable", "disable"}, desc: "The action.",
		}, changedIngestor()},
	},
	{
		name: "delete_destination", title: "Remove a destination", write: true, destructive: true,
		method: http.MethodDelete, path: "/destinations/{name}",
		desc:   "Remove a destination. Its queue is dropped. On Main: only a black hole that Main added.",
		params: []param{nameParam(), changedIngestor()},
	},
	{
		name: "update_receiver", title: "Change a receiver", write: true, destructive: true,
		method: http.MethodPut, path: "/receivers/{kind}",
		desc: "Change the settings of a receiver: max_request_size, max_streams (arrow) and cors (http). " +
			"The listen address, the TLS and the tokens come from the config file and do not change.",
		params: []param{
			{name: argKind, typ: tString, in: inPath, required: true, desc: "The receiver kind, such as grpc, http or arrow."},
			bodyParam("The receiver: {\"listen\": \"<current address>\", \"max_request_size\": \"16MiB\", " +
				"\"cors\": {\"allowed_origins\": [\"*\"]}}. The kafka receiver has topics, encoding, group_id and " +
				"initial_offset."),
			changedIngestor(),
		},
	},
	{
		name: "receiver_action", title: "Enable or disable a receiver", write: true, destructive: true,
		method: http.MethodPost, path: "/receivers/{kind}/{action}",
		desc: "Enable or disable a receiver.",
		params: []param{
			{name: argKind, typ: tString, in: inPath, required: true, desc: "The receiver kind, such as grpc, http or kafka."},
			{
				name: argAction, typ: tString, in: inPath, required: true,
				enum: []string{"enable", "disable"}, desc: "The action.",
			},
			changedIngestor(),
		},
	},
	{
		name: "set_processors", title: "Set transforms and filters", write: true, destructive: true,
		method: http.MethodPut, path: "/processors",
		desc: "Replace the OTTL transform and filter steps of the pipeline. Check them first with lint_ottl " +
			"and preview_processors. On Main, this publishes them to all ingestors as cluster settings.",
		params: []param{bodyParam("The steps: {\"processors\": [...]}.")},
	},
	{
		name: "set_sampling", title: "Set forwarding sampling", write: true, destructive: true,
		method: http.MethodPut, path: "/sampling",
		desc: "Replace the sampling of the forwarded traces. head: {sampling_percentage, hash_salt}; tail: " +
			"{decision_wait, num_traces, policies_yaml} with Collector tail_sampling policies. Omit a stage to turn " +
			"it off. Test tail policies first with simulate_tail_sampling. On Main, this publishes it to all " +
			"ingestors as cluster settings.",
		params: []param{bodyParam("The sampling, for example {\"head\": {\"sampling_percentage\": 25}}.")},
	},
	{
		name: "set_clock_skew_settings", title: "Set clock-skew thresholds", write: true,
		method: http.MethodPut, path: "/clockskew/settings",
		desc:   "Set when an item is flagged: future_tolerance (default 2s) and max_delay (default 5m), as durations.",
		params: []param{bodyParam("The thresholds, for example {\"future_tolerance\": \"1s\", \"max_delay\": \"10m\"}.")},
	},
	{
		name: "reset_clock_skew", title: "Reset clock skew", write: true, destructive: true,
		method: http.MethodDelete, path: "/clockskew",
		desc: "Forget the clock-skew rows of one signal, or of all signals.", params: []param{signalQuery()},
	},
	{
		name: "reset_pipeline_map", title: "Reset pipeline map", write: true, destructive: true,
		method: http.MethodDelete, path: "/map",
		desc: "Forget the flows of the pipeline map, of one signal or of all.", params: []param{signalQuery()},
	},
	{
		name: "set_duplicate_settings", title: "Set duplicate window", write: true,
		method: http.MethodPut, path: "/duplicates/settings",
		desc:   "Set the window of the duplicate detector (default 1m) and max_items it remembers (default 200000).",
		params: []param{bodyParam("The settings, for example {\"window\": \"5m\", \"max_items\": 500000}.")},
	},
	{
		name: "reset_duplicates", title: "Reset duplicates", write: true, destructive: true,
		method: http.MethodDelete, path: "/duplicates",
		desc:   "Forget the duplicate rows of one signal, or the remembered items and the rows of all signals.",
		params: []param{signalQuery()},
	},
	{
		name: "reset_arrow_sizes", title: "Reset OTel Arrow sizes", write: true, destructive: true,
		method: http.MethodDelete, path: "/arrow",
		desc: "Set the OTel Arrow size stats of the receiver and of all destinations to zero.",
	},
	{
		name: "set_opamp_remote_config", title: "Send a remote config to an OpAMP agent", write: true,
		destructive: true, network: true, method: http.MethodPut, path: "/opamp/agents/{id}/config",
		desc: "Send a config (YAML) to an OpAMP agent with accepts_remote_config. The agent replaces its " +
			"config with it. The proxy refuses a config with lint errors (see lint_collector_config). Env refs " +
			"such as ${env:VAR} go to the agent as they are. The status is in remote_config_status.",
		params: []param{
			idParam("The instance id of the agent."),
			{name: "config", typ: tString, in: inBody, required: true, desc: "The full config (YAML)."},
		},
	},
	{
		name: "restart_opamp_agent", title: "Restart an OpAMP agent", write: true, destructive: true, network: true,
		method: http.MethodPost, path: "/opamp/agents/{id}/restart",
		desc:   "Ask an OpAMP agent to restart. Only for agents with accepts_restart.",
		params: []param{idParam("The instance id of the agent.")},
	},
	{
		name: "redact_pii", title: "Redact PII", write: true, destructive: true,
		method: http.MethodPost, path: "/pii/redact",
		desc: "Add an OTTL step to the transform chain that replaces the values of one PII finding with *** in " +
			"the forwarded data. Give the signal, where, key and kind of a row of get_pii_findings.",
		params: []param{
			{name: argSignal, typ: tString, in: inBody, enum: ottlSignals, required: true, desc: descSignal},
			{name: "where", typ: tString, in: inBody, required: true, desc: "The where of the finding."},
			{name: "key", typ: tString, in: inBody, desc: "The key of the finding (empty for the log body)."},
			{name: argKind, typ: tString, in: inBody, required: true, desc: "The kind of the finding."},
		},
	},
	{
		name: "reset_pii", title: "Reset PII findings", write: true, destructive: true,
		method: http.MethodDelete, path: "/pii",
		desc: "Forget the PII findings of one signal, or of all signals.", params: []param{signalQuery()},
	},
	{
		name: "set_limits", title: "Set backend limits", write: true, method: http.MethodPut, path: "/limits",
		desc: "Replace the backend limits that the checks look for. Keys: max_request_size and max_log_body_size " +
			"(sizes such as \"4MiB\"), max_attribute_name_length, max_attribute_value_length, max_attributes, " +
			"max_metric_labels, max_metric_series and max_attribute_values (numbers; the last two count the series of " +
			"a metric and the values of its attributes in 1 hour). A missing key or 0 is off.",
		params: []param{bodyParam("The limits, for example {\"max_request_size\": \"4MiB\", \"max_metric_labels\": 27}.")},
	},
	{
		name: "update_settings", title: "Change settings", write: true, method: http.MethodPut, path: "/settings",
		desc: "Change the settings: the answer mode (response_mode: primary or async) and the resource " +
			"attributes that name the service (service_attributes, in order; service.name is always the last " +
			"fallback). A field that the body leaves out keeps its value. Main publishes them for all ingestors, " +
			"and the service attributes for all analyzers too.",
		params: []param{bodyParam("The settings.")},
	},
	{
		name: "reset_stats", title: "Reset statistics", write: true, destructive: true,
		method: http.MethodPost, path: "/stats/{signal}/reset",
		desc: "Set the counters of a signal to zero. The stats history stays. On Main it is a logical reset: Main " +
			"shows the counts since now; the ingestors keep theirs; on Main the reset of a detector hides the " +
			"findings last seen before it.",
		params: []param{signalParam()},
	},
	{
		name: "delete_stats_history", title: "Delete the stats history", write: true, destructive: true,
		method: http.MethodDelete, path: "/stats/history",
		desc: "Remove the stored stats history of all signals. The live counters and the raw items stay.",
	},
	{
		name: "start_replay", title: "Replay a capture", write: true, network: true,
		method: http.MethodPost, path: "/replays",
		desc: "Send the items of a capture again, to a configured destination or through the pipeline, at a " +
			"speed or rate, with time shift, new ids and loops.",
		params: []param{
			{name: argCapture, typ: tString, in: inBody, required: true, desc: "The capture id."},
			{name: argSource, typ: tString, in: inBody, enum: sources, desc: "Where the items come from."},
			{name: "destination", typ: tString, in: inBody, desc: "A configured destination. Empty: the pipeline."},
			{name: "speed", typ: "number", in: inBody, desc: "1 is real time, 0 is as fast as possible."},
			{name: "rate", typ: "number", in: inBody, desc: "The maximum requests per second (0: no limit)."},
			{name: "loops", typ: tInt, in: inBody, desc: "The number of passes; 0 repeats until stopped."},
			{name: "time_shift", typ: tBool, in: inBody, desc: "Move the timestamps to the send time."},
			{name: "new_ids", typ: tBool, in: inBody, desc: "New trace and span ids for each pass."},
			instanceOfDest(),
		},
	},
	{
		name: "compare_destinations", title: "Compare destinations", write: true, network: true,
		method: http.MethodPost, path: "/compare",
		desc: "Send the same captured items to 2 to 8 configured destinations, one attempt per request, and " +
			"compare the answers: accepted and rejected items, codes, errors, latency and a list of differences.",
		params: []param{
			{name: argCapture, typ: tString, in: inBody, required: true, desc: "A capture id, or a live tail."},
			{name: argSource, typ: tString, in: inBody, enum: sources, desc: "Where the items come from."},
			{name: "destinations", typ: tArray, in: inBody, required: true, desc: "2 to 8 configured destinations."},
			{name: "limit", typ: tInt, in: inBody, desc: "The maximum number of items (newest), default 1000, max 10000."},
			{name: "batch_size", typ: tInt, in: inBody, desc: "Items per request, default 100, max 1000."},
			instanceOfDest(),
		},
	},
	{
		name: "start_load", title: "Start a load test", write: true, network: true,
		method: http.MethodPost, path: "/loads",
		desc: "Send a composed OTLP request again and again at a rate (requests/s), with workers, for a duration " +
			"or a number of requests. Placeholders such as {{trace_id}} and {{now}} make each request new.",
		params: []param{
			bodyParam("signal, otlp (OTLP JSON), route (direct or proxy), target {destination}, " +
				"rate, duration_s, requests, workers, capture, edits, processors (custom steps, route direct only)."),
			instanceOfDest(),
		},
	},
	{
		name: "stop_load", title: "Stop a load test", write: true,
		method: http.MethodPost, path: "/loads/{id}/stop",
		desc:   "Stop a running load test.",
		params: []param{idParam("The load run id."), runInstance()},
	},
	{
		name: "stop_replay", title: "Stop a replay", write: true, method: http.MethodPost, path: "/replays/{id}/stop",
		desc:   "Stop a running replay.",
		params: []param{idParam("The replay id."), runInstance()},
	},
	{
		name: "send_otlp", title: "Send an OTLP request", write: true, network: true,
		method: http.MethodPost, path: "/compose/send",
		desc: "Send a composed OTLP request (JSON) to a configured destination or through the pipeline. Use " +
			"get_capture_item or the compose templates as a start. Custom processors change the request before " +
			"a direct send, and the result shows each step's counters.",
		params: []param{{
			name: argBody, typ: tObject, in: inWhole, required: true,
			desc: "The send request: signal, otlp (OTLP JSON), route (direct or proxy), target {destination}, " +
				"processors (optional transform and filter steps for this send only, as for set_processors; " +
				"route direct only).",
		}},
	},
	{
		name: "reload_config", title: "Reload the config file", write: true, destructive: true,
		method: http.MethodPost, path: "/config/reload",
		desc: "Read the config file again and apply it. Changes made at runtime that are not saved are lost.",
	},
	{
		name: "save_config", title: "Save the config file", write: true, method: http.MethodPost, path: "/config/save",
		desc: "Write the running config to the config file (comments and references stay).",
	},
}

// instanceOfDest selects the ingestor of a destination tool on Main.
func instanceOfDest() param {
	return param{
		name: paramInstance, typ: tString, in: inQuery,
		desc: "Main only: the ingestor that runs it. Default: a running ingestor that has the destination.",
	}
}

// runInstance selects the ingestor of a replay or a load test on Main.
func runInstance() param {
	return param{
		name: paramInstance, typ: tString, in: inQuery,
		desc: "Main only: only the runs of this ingestor. Default: the runs of all ingestors.",
	}
}

// instanceOfPipeline selects the ingestor whose pipeline a tool uses on Main.
func instanceOfPipeline() param {
	return param{
		name: paramInstance, typ: tString, in: inQuery,
		desc: "Main only: the ingestor whose pipeline to use. Default: the first running ingestor.",
	}
}

// changedIngestor selects the ingestor that a tool changes on Main.
func changedIngestor() param {
	return param{
		name: paramInstance, typ: tString, in: inQuery,
		desc: "Main only: the id of the ingestor to change, from list_instances. Necessary with two or more " +
			"ingestors. The change is a new version of its overrides (get_cluster_settings shows its state).",
	}
}

// paramInstance is the query parameter that selects one instance on Main.
const paramInstance = "instance"
