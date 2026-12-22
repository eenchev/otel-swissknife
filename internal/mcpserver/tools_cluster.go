package mcpserver

import "net/http"

// clusterTools read Main's view of a distributed setup
// (docs/cluster.md). In the other roles they get 404.
var clusterTools = []tool{
	{
		name: "get_cluster", title: "Cluster summary", method: http.MethodGet, path: "/cluster",
		desc: "Main only: the count of the current instance boots by role (main, ingestor, analyzer) and " +
			"health (up, stale, offline, stopped), the archive partitions, the leased partitions, the pending " +
			"events and the shared storage (type, bucket, prefix, region, endpoint host). errors lists the " +
			"status snapshots that Main could not read.",
	},
	{
		name: "list_instances", title: "Cluster instances", method: http.MethodGet, path: "/cluster/instances",
		desc: "Main only: the instance boots from the shared status registry, a page at a time, with their " +
			"health, state, version, heartbeat age and role details (ingestor: receivers, protocols, " +
			"destinations, archive writes; analyzer: leases, events, errors, lag). stale and offline mean the " +
			"heartbeat stopped: the state can be old.",
		params: []param{
			{name: "role", typ: tString, in: inQuery, enum: []string{"main", "ingestor", "analyzer"}, desc: "Only this role."},
			{name: "health", typ: tString, in: inQuery, enum: []string{"up", "stale", "offline"}, desc: "Only this health."},
			{name: paramInstance, typ: tString, in: inQuery, desc: "Only this instance id."},
			{name: "current", typ: tString, in: inQuery, enum: []string{"true"}, desc: "Leave out older boots."},
			{name: "offset", typ: tInt, in: inQuery, desc: "The first entry of the page (default 0)."},
			{name: argLimit, typ: tInt, in: inQuery, desc: "The page size (default 50, at most 500)."},
		},
	},
	{
		name: "get_instance", title: "Cluster instance", method: http.MethodGet, path: "/cluster/instances/{instance}",
		desc: "Main only: all boots of one instance, newest first, with their status and details.",
		params: []param{{
			name: paramInstance, typ: tString, in: inPath, required: true,
			desc: "The instance id, from list_instances.",
		}},
	},
	{
		name: "list_command_audit", title: "Command audit", method: http.MethodGet, path: "/cluster/commands",
		desc: "Main only: the audit records of the commands that Main sent to the ingestors, newest first: id, " +
			"ingestor, kind, actor, target, status (ok, failed, refused, expired), times and error. No payloads.",
		params: []param{
			{name: paramInstance, typ: tString, in: inQuery, desc: "Only this ingestor."},
			{name: "limit", typ: tInt, in: inQuery, desc: "Most records (default 100, at most 1000)."},
		},
	},
	{
		name: "list_partitions", title: "Archive partitions", method: http.MethodGet, path: "/cluster/partitions",
		desc: "Main only: each archive partition with its lease holder (analyzer, boot, epoch, expiry) and " +
			"the backlog (checkpoint, pending segments, events, bytes, oldest) of the 10 ingestor streams with the " +
			"most pending events (stream_count counts all). more: the stream has more than Main read.",
		params: []param{{name: "partition", typ: tInt, in: inQuery, desc: "Only this partition, with all its streams."}},
	},
	{
		name: "list_finding_snapshots", title: "Committed findings", method: http.MethodGet, path: "/cluster/findings",
		desc: "Main only: the committed findings snapshot of each partition, which the findings on Main come " +
			"from. state is ok, empty (no commit yet), stale (waiting events, but no progress for stale_after), " +
			"missing or bad (no findings; not zero). Also the time, the writer, the mark and checkpoint of at " +
			"most 10 streams, the last loss (lost), and the rows, cap and overflow of each detector.",
	},
	{
		name: "get_cluster_settings", title: "Desired settings", method: http.MethodGet, path: "/cluster/settings",
		desc: "Main only: the cluster-wide desired settings of the ingestors, and per ingestor the override " +
			"version and the state: applied, pending, rejected (with the error) or offline. want_revision is the " +
			"digest of the settings it must run, applied.revision the one it runs (none: only its config file). " +
			"editor and traffic_editor tell what the caller can change.",
	},
	{
		name: "get_ingestor_settings", title: "Ingestor overrides", method: http.MethodGet,
		path:   "/cluster/settings/{instance}",
		desc:   "Main only: the overrides of one ingestor (receivers, destinations, faults and added black holes).",
		params: []param{{name: paramInstance, typ: tString, in: inPath, required: true, desc: "The ingestor id."}},
	},
	{
		name: "list_settings_changes", title: "Settings changes", method: http.MethodGet,
		path: "/cluster/settings/changes",
		desc: "Main only: the changes of the desired settings of the ingestors and the analyzers, newest first: " +
			"actor, time, scope, version, revision, changed fields and affected instances. No values.",
		params: []param{{name: "limit", typ: tInt, in: inQuery, desc: "Most changes (default 100, at most 1000)."}},
	},
	{
		name: "get_analyzer_settings", title: "Analyzer settings", method: http.MethodGet,
		path: "/cluster/analyzer-settings",
		desc: "Main only: the cluster-wide detector settings of the analyzers (limits, duplicates, clock_skew), " +
			"the override version of each analyzer, and the state of each analyzer: applied, pending, rejected " +
			"(with the error) or offline, with want_revision and applied.revision as in get_cluster_settings.",
	},
	{
		name: "get_analyzer_overrides", title: "Analyzer overrides", method: http.MethodGet,
		path:   "/cluster/analyzer-settings/{instance}",
		desc:   "Main only: the detector settings of one analyzer, on top of the cluster-wide ones.",
		params: []param{{name: paramInstance, typ: tString, in: inPath, required: true, desc: "The analyzer id."}},
	},
}

// clusterWriteTools change the desired settings of the ingestors
// (docs/cluster.md#settings-from-main).
var clusterWriteTools = []tool{
	{
		name: "reload_instance", title: "Reload an instance", write: true, destructive: true, method: http.MethodPost,
		path: "/cluster/instances/{instance}/reload",
		desc: "Main only: make one ingestor or analyzer read its config file again, as SIGHUP does. The settings " +
			"from Main stay on top of the file. A bad file changes nothing. The answer has the fingerprint of the " +
			"file; get_live_config shows the result.",
		params: []param{{
			name: paramInstance, typ: tString, in: inPath, required: true,
			desc: "The instance id, from list_instances.",
		}},
	},
	{
		name: "set_cluster_settings", title: "Publish cluster settings", write: true, method: http.MethodPut,
		path: "/cluster/settings",
		desc: "Main only: publish the next cluster-wide settings version (give the version you read; 409: read " +
			"again): response_mode, processors, sampling, service_attributes, self_metrics, telemetry. " +
			"Needs shared_storage.settings_editors. The " +
			"running ingestors check it first; 422 names the ones that failed, nothing is published. Publish " +
			"anyway: force true, preflight <id>.",
		params: []param{bodyParam("version (the current version), settings, and for a publish anyway force and preflight.")},
	},
	{
		name: "set_ingestor_settings", title: "Publish ingestor overrides", write: true, destructive: true,
		method: http.MethodPut, path: "/cluster/settings/{instance}",
		desc: "Main only: publish the next version of the overrides of one ingestor. settings: receivers " +
			"{kind: fields}, destinations {name: fields}, blackholes {name: fields} to add, self_metrics, " +
			"telemetry. The fields are those of update_receiver and update_destination, which publish one change. Switches " +
			"and faults can stop traffic: they need shared_storage.traffic_editors.",
		params: []param{
			{name: paramInstance, typ: tString, in: inPath, required: true, desc: "The ingestor id."},
			bodyParam("version (the current version) and settings."),
		},
	},
	{
		name: "set_analyzer_settings", title: "Publish analyzer settings", write: true, method: http.MethodPut,
		path: "/cluster/analyzer-settings",
		desc: "Main only: publish the next detector settings version of the analyzers (give the version you read; " +
			"409: read again): limits, duplicates, clock_skew, service_attributes, " +
			"self_metrics, telemetry. The running analyzers check it first; 422 names the " +
			"ones that failed. Publish anyway: force true, preflight <id>.",
		params: []param{bodyParam("version (the current version), settings, and for a publish anyway force and preflight.")},
	},
	{
		name: "set_analyzer_overrides", title: "Publish analyzer overrides", write: true, method: http.MethodPut,
		path: "/cluster/analyzer-settings/{instance}",
		desc: "Main only: publish the next version of the detector settings of one analyzer: limits, duplicates, " +
			"clock_skew, self_metrics, telemetry.",
		params: []param{
			{name: paramInstance, typ: tString, in: inPath, required: true, desc: "The analyzer id."},
			bodyParam("version (the current version) and settings."),
		},
	},
}
