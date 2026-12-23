package mcpserver

import "net/http"

// More tools: the Composer helpers, the filter fields of a signal, run
// status, the live config, readiness and the resets of the analyses.

// allTools are the read and the write tools.
func allTools() []tool {
	out := append([]tool{}, readTools...)
	out = append(out, moreReadTools...)
	out = append(out, clusterTools...)
	out = append(out, writeTools...)
	out = append(out, clusterWriteTools...)
	return append(out, moreWriteTools...)
}

var moreReadTools = []tool{
	{
		name: "get_signal_meta", title: "Filter fields of a signal", method: http.MethodGet, path: "/meta/{signal}",
		desc: "The fields, the operators and the item types that a capture filter of a signal can use. Read it " +
			"before create_capture, to write match rules that the proxy accepts. persist tells if a capture " +
			"store is set, so that persist: true keeps a capture after a restart.",
		params: []param{signalParam()},
	},
	{
		name: "get_cardinality_metric", title: "Cardinality of one metric", method: http.MethodGet,
		path: "/cardinality/metric",
		desc: "The attributes of one metric, with the distinct values and the top values of each. Use it after " +
			"get_cardinality to find the label that makes the most series.",
		params: []param{{name: "name", typ: tString, in: inQuery, required: true, desc: "The metric name."}},
	},
	{
		name: "list_compose_templates", title: "Composer templates", method: http.MethodGet,
		path: "/compose/templates",
		desc: "The OTLP templates of each signal that get_compose_template gives, by kind.",
	},
	{
		name: "get_compose_template", title: "Composer template", method: http.MethodGet, path: "/compose/template",
		desc: "An OTLP/JSON request from a template, ready to change and give to send_otlp or start_load.",
		params: []param{
			{name: argSignal, typ: tString, in: inQuery, enum: signals, required: true, desc: descSignal},
			{name: argKind, typ: tString, in: inQuery, desc: "The template kind, from list_compose_templates."},
		},
	},
	{
		name: "compose_from_capture", title: "OTLP from captured items", method: http.MethodPost,
		path: "/compose/from-capture",
		desc: "Captured items as one OTLP/JSON request, ready to change and give to send_otlp. Give seqs, a " +
			"trace_id, or all.",
		params: []param{
			{name: argCapture, typ: tString, in: inBody, required: true, desc: "The capture id, such as tail-traces."},
			{name: "seqs", typ: tArray, items: tInt, in: inBody, desc: "The sequence numbers of the items."},
			{name: "trace_id", typ: tString, in: inBody, desc: "All captured items of this trace."},
			{name: "all", typ: tBool, in: inBody, desc: "All items of the capture."},
		},
	},
	{
		name: "list_compose_results", title: "Composer results", method: http.MethodGet, path: "/compose/results",
		desc: "The newest sends of send_otlp and of the UI Composer, with the answer of the destination and the " +
			"counters of the custom steps.",
	},
	{
		name: "get_load", title: "Load test", method: http.MethodGet, path: "/loads/{id}",
		desc:   "One load test: state, sent requests, errors, actual rate and latency.",
		params: []param{idParam("The load run id, from start_load or list_loads."), runInstance()},
	},
	{
		name: "get_replay", title: "Replay", method: http.MethodGet, path: "/replays/{id}",
		desc:   "One replay: state, pass, sent items and errors.",
		params: []param{idParam("The replay id, from start_replay or list_replays."), runInstance()},
	},
	{
		name: "get_live_config", title: "Live config", method: http.MethodGet, path: "/config",
		desc: "The config that runs now, with the UI changes, as YAML. Secret values are redacted. Compare " +
			"with get_config_file_redacted to see what the file has.",
		params: []param{{
			name: paramInstance, typ: tString, in: inQuery,
			desc: "Main only: the id of an ingestor or an analyzer, from list_instances. Default: Main itself.",
		}},
	},
	{
		name: "get_self_metric_groups", title: "Self-metric groups", method: http.MethodGet, path: "/self-metrics",
		desc: "The groups of the proxy's own metrics (/metrics and OTLP): name, default, if it is on, and what it " +
			"has. core is always on. Each group is one row of the Grafana dashboard.",
		params: []param{ownInstance()},
	},
	{
		name: "get_self_telemetry", title: "Own logs and OTLP export", method: http.MethodGet, path: "/self-telemetry",
		desc: "The log level and format of the proxy, if the OTLP export of its own logs and metrics is on, the metrics " +
			"interval, and the export targets of the config (read-only). No target means no export.",
		params: []param{ownInstance()},
	},
	{
		name: "get_health", title: "Process health", method: http.MethodGet, path: "/health",
		desc: "The health of the proxy process itself, not of the traffic: ready and the reason, the role, version, " +
			"start time, memory, goroutines, and the inspection queue (dropped: requests that were forwarded but " +
			"not inspected). For the other processes of a distributed setup, use list_instances.",
	},
	{
		name: "get_readiness", title: "Readiness", method: http.MethodGet, path: "/readyz", root: true,
		desc: "If the proxy accepts OTLP: ready is true when every enabled receiver listens. reason tells what " +
			"is wrong, and receivers gives the state of each receiver.",
	},
}

// ownInstance selects the process whose own logs and metrics a tool is for.
func ownInstance() param {
	return param{
		name: paramInstance, typ: tString, in: inQuery,
		desc: "Main only: the id of an ingestor or an analyzer, from list_instances. A change is a new version of " +
			"its overrides. Default: Main itself.",
	}
}

var moreWriteTools = []tool{
	{
		name: "set_self_metric_groups", title: "Turn self-metric groups on or off", write: true,
		method: http.MethodPut, path: "/self-metrics",
		desc: "Replace the settings of the self-metric groups. A group that is not given goes back to its " +
			"default. core cannot be off. See get_self_metric_groups for the names.",
		params: []param{ownInstance(), {
			name: "groups", typ: tObject, in: inBody, required: true,
			desc: "Group name to true or false, for example {\"destination_histograms\": true, \"pii\": false}.",
		}},
	},
	{
		name: "set_self_telemetry", title: "Change the log level and own OTLP export", write: true,
		method: http.MethodPut, path: "/self-telemetry",
		desc: "Change the log level or format, turn the OTLP export of the own logs or metrics on or off, or set the " +
			"metrics interval (1s to 1h). Applies at once. The export targets come from the config only.",
		params: []param{
			ownInstance(),
			{name: "log_level", typ: tString, in: inBody, enum: []string{"debug", "info", "warn", "error"}, desc: "Level."},
			{name: "log_format", typ: tString, in: inBody, enum: []string{"text", "json"}, desc: "Console format."},
			{name: "logs_export", typ: tBool, in: inBody, desc: "Send the own logs over OTLP."},
			{name: "metrics_export", typ: tBool, in: inBody, desc: "Push the own metrics over OTLP."},
			{name: "metrics_interval", typ: tString, in: inBody, desc: "The push interval, such as 30s or 1m."},
		},
	},
	{
		name: "set_config_autosave", title: "Turn autosave on or off", write: true,
		method: http.MethodPut, path: "/config/autosave",
		desc: "Turn config_file.autosave on or off. When on, each change in the UI or by a tool is written to the " +
			"config file at once.",
		params: []param{{name: "enabled", typ: tBool, in: inBody, required: true, desc: "true turns autosave on."}},
	},
	{
		name: "reset_cardinality", title: "Reset cardinality", write: true, destructive: true,
		method: http.MethodDelete, path: "/cardinality",
		desc: "Forget the series and the attribute values that the cardinality explorer counted.",
	},
	{
		name: "reset_checks", title: "Reset check findings", write: true, destructive: true,
		method: http.MethodDelete, path: "/checks",
		desc: "Forget the schema and limit findings of one signal, or of all signals.", params: []param{signalQuery()},
	},
	{
		name: "reset_requests", title: "Reset request records", write: true, destructive: true,
		method: http.MethodDelete, path: "/requests/{signal}",
		desc: "Forget the recent export requests of a signal.", params: []param{signalParam()},
	},
}
