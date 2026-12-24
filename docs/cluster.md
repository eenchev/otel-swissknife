# Cluster status

In a distributed setup ([roles](roles.md)), each `main`, `ingestor` and `analyzer` process publishes a status snapshot to the shared storage ([instance-status registry](shared-storage.md#instance-status-registry)). Main reads all snapshots and the archive state (leases, checkpoints, backlog), and serves them in its API, its MCP tools and its UI. Main never calls the HTTP endpoints of the other processes, and the other processes do not need Main.

## Status snapshots

Each process writes its snapshot at start and after each `cluster.status_interval` (default 10s). The snapshot is also the heartbeat. At a normal stop, the process writes a last snapshot with the state `stopped`.

```yaml
role: ingestor
shared_storage:
  type: file
  dir: /tmp/osk-shared
cluster:
  status_interval: 10s
```

| Field | Meaning |
|---|---|
| `instance_id`, `boot_id`, `role` | The identity of the process boot. A new start has a new boot id. |
| `app_version`, `revision` | The build of the process. |
| `state` | `starting`, `ready`, `degraded` (new storage or processing errors since the last snapshot), `stopping` or `stopped`. |
| `self_metrics` | The self-metrics groups that are on. |
| `details.ingestor` | The receivers that are on (kind, address, TLS), the accepted and failed events of each source protocol, each destination (name, health, primary, sent and failed requests, queue depth) and the archive writes. |
| `details.main` | The revision of the capture catalog that Main wrote last, and the count of captures. With a [leader election](high-availability.md): `standby` on a replica that does not lead, and `leader_epoch`, the number of the leader. |
| `details.analyzer` | The leases that it holds (partition, epoch, expiry), the handled, duplicate and bad events, the last 10 bad events (`recent_bad`: event id, source ingestor, signal, protocol, times and the error, at most 200 characters, never the payload), the segments, errors, lost leases, compacted and expired segments, the processing lag, and the revision of the capture catalog that it applied (with the last sync error). |

A snapshot never has credentials, tokens, headers, endpoint URLs, configuration values or telemetry payloads. The registry also removes, as a second protection, each field whose name looks like a secret.

## Health

Main decides the health of each snapshot from the age of its last heartbeat:

| Health | When |
|---|---|
| `up` | The heartbeat is less than 3 intervals old. |
| `stale` | The heartbeat is 3 to 10 intervals old. The state can be old. |
| `offline` | The heartbeat is more than 10 intervals old, or the process stopped. |

The Cluster page shows `up` in green, `stale` in yellow and `offline` in red.

A boot of an instance that has a newer boot has `older_boot: true`. Main removes the offline snapshots that are older than 24 hours.

Main reads the registry and the archive at most once each 10 seconds (or each `status_interval`, when it is shorter). Many API calls share one read. A read costs about two small reads for each instance and four for each partition ([how many instances](roles.md#how-many-instances)). When a read fails, Main keeps the last view, adds the error to `errors`, and reads again after the same time. When a read is slow, a caller waits at most 2 seconds and then gets the last view, so Main stays fast when the shared storage does not. The traffic, the findings and the resets on Main obey the same rules.

When no ingestor or no analyzer runs (up or stale), the summary (`GET /api/v1/cluster`) has `warnings` and the Cluster page shows them. Without an analyzer, the warning tells the events that wait: the archive grows, because the analyzers run its retention. An instance goes offline only after 10 missed heartbeats, so a short gap does not show a warning.

## UI

The **Overview** and the signal pages of Main show only the OTLP data, as in the standalone role. The **Cluster** tab, the first tab of the top bar, shows the distributed setup. A red dot on it shows a [problem](health.md). The top of the page has tiles (the running processes of each role with the stale and offline ones, the leased partitions and the pending events), the [refresh controls](#ui-refresh), and the read errors. Below are these tabs:

- **Health** (`#/cluster`): the [diagram](#diagram) of the processes. Below it, for each ingestor, the health, the written events per second (from two heartbeats), the failed events and the pending bytes. For each analyzer, the health, the handled events per second, the lag, the bad events, the errors and the leased partitions.
- **Instances**: a table of the boots, one page of 50 at a time from the server, with filters for the role and the health, and "Current boots only". Click a row to open its detail: the identity, the state, the heartbeat, the self-metrics groups, and the details of the role. The detail of an ingestor has a link to its receivers and destinations on the **Pipeline** page. A stale or offline boot has a note that its state can be old.
- **Partitions**: each partition with its lease (leased or free), its analyzer (the processing identity, with the epoch and the expiry), its pending events, and the backlog of each ingestor stream (the source identity). Above the table is the state of the [committed findings](analyzer.md#durable-findings) that **Insights** shows.
- **Logs and metrics**: the [own logs and metrics of each process](#own-logs-and-metrics-of-each-process), and the config file of Main.
- **Settings**: the [settings from Main](#settings-from-main).

### Diagram

The diagram shows Main, the ingestors, the analyzers and the shared storage. Each process has one line to the shared storage, because no process calls another one. With a [Kafka log](kafka-log.md), the box of the shared storage also has the topic. The dots on a line show the direction of the data: an ingestor writes events, an analyzer reads them, and Main reads the results. The analyzers also write captures and findings, and Main also writes settings, but the diagram does not show this.

- A box shows the instance, its work (the events per second, the leased partitions, or the version of Main) and its state with the age of the last heartbeat. The box of the shared storage shows its type and identity (for S3 the bucket, the prefix, the region and the endpoint host; for `file` the folder), the leased partitions and the pending events. It never shows credentials.
- A running process has a solid box and a green dot. A `stale` or `degraded` process is yellow. An `offline` process (it went away without a normal stop) is red. A stale or offline process has a dashed line.
- A process that stopped normally is grey, with a dashed box and the state `stopped`. It is not a failure, thus it does not set the red dot on the **Cluster** tab.
- The gone processes (offline or stopped) are the last ones of their group. They go away after `cluster.show_gone` of Main (default 1h, at most 24h). A process that comes back with the same instance id shows one time, as running.
- With more than one Main, the box shows `leader`, `standby` or `former leader` (a leader that went away). The leader has a thick border, and only its line has dots. A standby is a healthy process.
- Click a box to open the detail of the instance. Click the shared storage to open **Partitions**.
- Drag a box to move it. On a touch screen, hold it until it is loose, then move it: a short touch scrolls the page. A box stays in the part of the diagram that you see. A refresh keeps the boxes in their places. **Fit** or a reload puts them back.
- The buttons below the diagram zoom it. Ctrl or ⌘ with the mouse wheel, or two fingers, also zoom it.
- The diagram has at most 4 Main processes, 10 ingestors and 10 analyzers. When there are more, the running ones with a problem come first and the gone ones last, and a link opens **Instances**.

On a phone, the ingestors and the analyzers are below the shared storage, so the text stays large.

## API

These endpoints are only in the `main` role. The other roles answer 404.

| Endpoint | Answer |
|---|---|
| `GET /api/v1/cluster` | The count of the current boots by role and health (a process that stopped normally counts as `stopped`, not as `offline`), the partition count, the leased partitions, the pending events, the shortest heartbeat interval of the running instances (`status_interval_ns`), `cluster.show_gone` (`show_gone_ns`), and the type and identity of the shared storage (`storage`). The identity has no keys, and only the host of an endpoint URL. |
| `GET /api/v1/cluster/instances` | The boots, a page at a time: `offset` and `limit` (default 50, at most 500), with `total`. Filters: `role`, `health`, `instance`, `current=true` (no older boots). |
| `GET /api/v1/cluster/instances/{instance}` | All boots of one instance, newest first. |
| `GET /api/v1/cluster/partitions` | Each partition with its lease holder (analyzer id and boot, epoch, expiry, `leased`), the count of its streams (`stream_count`) and the backlog of the 10 ingestor streams with the most pending events (checkpoint, pending segments, events and bytes, oldest pending event). `?partition=N` gives one partition with all its streams. |

A running ingestor tells the backlog of its own streams in its status snapshot. Thus the backlog can be one `status_interval` old. Main reads the backlog from the archive only for the ingestors that ended, and for ingestors of an older version. That read stops at 100 pending segments of a stream: `more: true` tells that the stream has more.

The MCP tools `get_cluster`, `list_instances`, `get_instance`, `list_partitions` and `list_command_audit` (group `cluster`) call these endpoints. The tools that change settings are there when the user of the MCP server is an editor ([MCP](mcp.md#tools-and-rights)).

## Metrics

The `cluster` self-metrics group (on by default, `main` role only) exports the view of Main as gauges. The labels have fixed values only (`role`, `health`). They have no instance ids.

| Metric | Value |
|---|---|
| `otel_swissknife_cluster_instances{role,health}` | Current boots by role and health. Each series is there, also at 0. |
| `otel_swissknife_cluster_heartbeat_age_seconds{role}` | Age of the oldest heartbeat of the running boots (up or stale). |
| `otel_swissknife_cluster_partitions` | Partitions of the archive. |
| `otel_swissknife_cluster_leased_partitions` | Partitions with a valid lease. |
| `otel_swissknife_cluster_pending_events` | Events that no analyzer checkpointed yet. |
| `otel_swissknife_cluster_pending_bytes` | Bytes of the pending segments. |
| `otel_swissknife_cluster_oldest_pending_seconds` | Age of the oldest pending event (0 without backlog). |
| `otel_swissknife_cluster_analyzers_behind_catalog` | Running analyzers that did not apply the last capture catalog yet. |
| `otel_swissknife_cluster_read_errors` | Errors of the last read of the registry and the archive. |
| `otel_swissknife_cluster_finding_partitions` | Partitions by the state of their committed findings (`state`: ok, empty, stale, missing, bad; see [On Main](analyzer.md#on-main)). |
| `otel_swissknife_cluster_findings_age_seconds` | Age of the oldest committed findings snapshot that Main shows. |

A scrape uses the same cached view as the API: it does not read the shared storage more than once each view interval. The `main` dashboard has the `cluster` row ([dashboards](dashboards.md)). The health metrics of each process stay in the groups of its role (`ingest`, `analyzer`). Main also exports the pipeline metrics of all ingestors and analyzers ([Pipeline metrics on Main](self-metrics.md#pipeline-metrics-on-main)).

The state that Main shows does not come from the self-metrics. The status snapshots, the health and the backlog are always there. If you turn off self-metric groups (for example the histograms or the `analyzer` group), the Cluster page and the API still show the backlog, the bad events, the errors and the health of each process.

## Capture definitions

Main owns the capture definitions. Set the captures in the config of Main, or make them in its UI, API or MCP tools. The analyzer and ingestor roles refuse a `captures` section.

1. Main writes the catalog to the shared storage, at `defs/v1/<tenant>/captures.json`, after each `status_interval`. Only a change makes a new revision. Main is the only writer of the catalog.
2. Each analyzer reads the catalog after each `status_interval`, and at its start before it takes leases. It applies a new revision as one step: it checks all definitions first, and a bad definition changes nothing. Then it creates the new captures, applies the changed ones and deletes the captures that the catalog does not have. A changed capture keeps its items when its signal stays.
3. The analyzer status shows the revision that it applied. An analyzer that shows an older revision than Main is still in sync, or has a sync error.

A capture that Main deletes is deleted on each analyzer, with its stored items. At a restart, Main takes its captures from its config, then the catalog adds the captures that the config does not have (for example, the captures made in the UI). When Main is not available, the analyzers keep the last catalog that they applied.

## Consolidated captures

Each analyzer saves the items of all captures in its own partitions of the capture store in `shared_storage` ([capture store](roles.md#capture-store)). Main reads all partitions of each capture in its catalog each 10 seconds (Main saves nothing, so it does not use `storage.save_interval`), and shows the items of all analyzers in one capture. Each item has two identities: `request.source` is the ingestor that received it (`ingestor_id`, `boot_id`), and `stored_by` is the analyzer that stored it (`instance_id`, `boot_id`). Main never writes items. The analyzers count their items separately, so Main gives each item its own `seq`, in the order in which Main read the items.

**Clear** of a capture on Main sets the time `cleared` in its definition. Main hides the items from before that time immediately. The analyzers get the time with the next revision of the catalog and remove the items. A capture that you import on Main stays only in the memory of Main, and goes away at a restart of Main. When you resume it, the analyzers also capture new items for it, and the capture stays in the catalog without the items of the bundle.

### Limit of a capture

`limits.max_items` is the limit of a capture in the cluster: Main shows at most this number of items, from all analyzers together.

- Main shows the newest items. With `stop_when_full: true`, it shows the first items.
- An analyzer does not know the items of the others. Thus each analyzer can keep and store up to `max_items` items of the capture. Plan the memory of an analyzer and the storage for this.
- Main reads only the newest segments, and decodes only the items that it shows. Thus the work of Main grows little when you add analyzers. With `stop_when_full: true`, Main reads all stored items of the capture one time.
- The counters (matched, stored) are the sums of all analyzers. They can be higher than `max_items`.

## Cluster stats history

In a distributed role, each process writes its own stats history to `stats/v1/<tenant>/<role>/<instance_id>/` in `shared_storage`. Main writes no history. Its history ranges (1 hour and more, `GET /api/v1/stats/{signal}/history`, the MCP tool `get_stats_history`) show the history of the ingestors:

1. Main finds the ingestors from the folders under `stats/v1/<tenant>/ingestor/` (one list call, each minute).
2. Main reads only the segments of the range, by key, at most 32 at the same time. It lists no segment keys. A segment that ended more than one step and one minute ago does not change, so Main keeps the sum of that segment over all ingestors in a cache.
3. Main adds the rows that have the same step time. The counters add up. The latency and span-duration percentiles come from the sums of the histogram buckets, not from an average of the percentiles of each ingestor. The top lists add up; the `metric_series` list keeps the largest value (a lower limit of the series of the cluster).
4. The answer has `instances` (the ingestors in the sums). When Main cannot read the history of an ingestor, the answer has the others and `missing` names that ingestor. The UI shows a note.

Add `?instance=<ingestor_id>` for the history of one ingestor. The UI has an ingestor list next to the time range. The history of an ingestor that stopped stays in the sums for the time that it ran, until its own retention would remove it (Main does not remove it; delete `stats/v1/<tenant>/ingestor/<id>/` by hand). The analyzers also write their history, but they count the same items again, so Main does not add them.

Limits:

- Set the same `storage.stats.levels` on Main and on the ingestors. Main reads only the steps that its own levels have.
- The ingestor writes a step when it ends. Before that, the live record of the ingestor has the steps in progress with their top lists, and Main adds them. Thus the last step on Main is as old as the live record (`cluster.status_interval`). The live 5 minutes come from the live records ([Traffic on Main](#traffic-on-main)).

### Remove the stats history

`DELETE /api/v1/stats/history` on Main (MCP `delete_stats_history`) removes the stats history of the cluster, as in the standalone role. Only `cluster.settings.editors` and `traffic_editors` can do this.

1. Main writes the time and the actor to `resets/v1/<tenant>/history.json`. From this moment, Main hides the steps from before that time.
2. In the next `status_interval`, each ingestor and each analyzer removes its own history. Then it writes the mark `cleared.json` to its folder in `stats/v1/<tenant>/`. An instance that does not run does this at its next start.
3. An instance that never runs again keeps its files in the storage. Main does not show them. To free the space, delete `stats/v1/<tenant>/<role>/<id>/` by hand.

## Commands from Main

Main has no destinations and does not call the other processes. On Main, these actions go to one ingestor as a command:

| Action | API on Main | Kind |
|---|---|---|
| **Send a sample** (Composer, the MCP send tool) | `POST /api/v1/compose/send` | `send` |
| **Test** a destination | `POST /api/v1/destinations/{name}/test` | `destination_test` |
| **Batches** of a destination | `GET /api/v1/destinations/{name}/batches` | `destination_batches` |
| Start the **load generator** | `POST /api/v1/loads` | `load_start` |
| Start a **replay** | `POST /api/v1/replays` | `replay_start` |
| Run a **backend compare** | `POST /api/v1/compare` | `compare` |
| **Stop** a load or a replay | `POST /api/v1/{loads,replays}/{id}/stop` | `run_stop` |

1. Main selects one ingestor: the `instance` query parameter (on the Pipeline page, the ingestor list), or a running ingestor that has the destination (any running ingestor for the proxy route). It prefers a boot that runs for at least `cluster.settle_time` (default 1m): a new boot, which can flap, gets the command only when no other ingestor has the destination. Main never sends one action to many ingestors.
2. Main writes the command to `cmd/v1/<tenant>/<ingestor_id>/<id>.json`, with the kind, the actor (the signed-in user of Main, `basic:<name>` or `oidc:<name>`, else `anonymous`; for the MCP server also [its client](mcp-roles.md#audit)) and the expiry (1 minute). With a [leader election](high-availability.md), the command also has the number of the leader, and an ingestor refuses a command of an earlier leader. Only Main writes commands. The kinds are a closed list: an ingestor refuses other kinds. A command has no endpoint and no config: the ingestor uses only its own config destinations, as in the standalone role.
3. The ingestor reads its commands each `cluster.commands.poll_interval` (default 1s) and runs them one at a time. Only a compare runs at the same time as the other commands, because it can take 2 minutes. Before it runs a command, it writes the result `res/v1/<tenant>/<ingestor_id>/<id>.json` with the status `running`, only when no result exists. Thus a command runs at most one time, also when Main writes it again or the ingestor restarts. Each kind has a time limit to start (send 1 minute, test 30 seconds, batches 10 seconds, load and stop 10 seconds, replay and reload 30 seconds, compare 2 minutes and 15 seconds).
4. The ingestor writes the outcome (`ok`, `failed`, `refused` or `expired`) to the result, and an audit record to `audit/v1/<tenant>/<ingestor_id>/<id>.json`: id, kind, actor, target, status, times and the start of the error. The audit record has no payload and no credentials.
5. Main reads the result, removes the command and shows the result, with the ingestor (`<destination> via ingestor <ingestor_id>`).

When an action fails, Main gives the status code and the error text of the standalone role: 404 for an unknown destination or run, 409 for a second compare, else 400. The answer also has the field `ingestor`. The UI and the MCP tools show it after the text: `(ingestor <ingestor_id>)`.

Each ingestor numbers its own runs. When two ingestors have a run with the same id, a stop without `instance` gets 409 and stops nothing. With `instance`, a stop also works for a run that started just now.

When the storage fails, nothing runs two times. Main writes a command again only when it is not stored, and an ingestor recognizes its own `running` result when the answer to the write was lost. A stop of the ingestor also writes the outcome of the running command.

An ingestor does not start a command after its expiry, and Main stops to wait when no ingestor starts it in this time. For a command that started, Main waits until the time limit of its kind. The ingestor removes the commands that are older than 2 minutes, the results that are older than 10 minutes, and the audit records that are older than 7 days. Set `cluster.commands.enabled: false` on an ingestor that must not run commands for Main. Main then does not select this ingestor, and refuses a command that names it.

An analyzer runs only one kind of command: `reload`. `cluster.commands.enabled: false` turns it off.

`GET /api/v1/cluster/commands` (MCP `list_command_audit`) lists the audit records of all ingestors, newest first (`?instance=` for one ingestor).

### Config of an instance

To see the config that an ingestor or an analyzer runs now, click the instance in **Cluster** and then **Show the live config**. It is the config file with the settings from Main on top. The secret values are redacted: each instance writes only the redacted text to its live record. `GET /api/v1/config?instance=<id>` gives the same text. The [Collector config](collector-config-generator.md) page makes a Collector config from the selected ingestor.

To make an instance read its config file again, click **Reload the file** (`POST /api/v1/cluster/instances/<id>/reload`, MCP `reload_instance`). It is the same as `SIGHUP` on that instance (see [Config reload](config-reload.md)):

- The user must be in `cluster.settings.traffic_editors`.
- The settings from Main stay on top of the new file.
- A bad file changes nothing, and Main shows the error.
- Main reloads one instance at a time. To reload Main itself, use `POST /api/v1/config/reload`.

### Runs on an ingestor

A load, a replay and a compare run on the ingestor that Main selects, with the destinations of that ingestor:

1. For a replay or a compare, Main reads the items from the consolidated captures (the `capture`, `from`, `to` and `limit` of the spec) and puts them in the command. The items of one command are at most 24 MiB: use a smaller time range or `limit` for more items. The items that do not go in the command count as `skipped`.
2. The ingestor runs the replay or the compare on these items. The run shows the capture of Main.
3. A replay that repeats until stopped (`loops` 0, or more than 1000) must not run on when Main is gone, because then nobody can stop it. While such a replay runs, Main renews a lease (`cmd/v1/<tenant>/replay-lease.json`) each `status_interval`. When the ingestor sees no renewal for 3 times `status_interval` (at least 1 minute), it stops the replay and tells the reason in its `error`. A restart of Main that is shorter does not stop the replay. A replay that ends by itself needs no lease.
4. A send, a load or a replay through the proxy pipeline goes to the ingress archive of the ingestor first, as the requests of the clients ([ingest](ingest.md#requests-that-the-ingestor-makes)). Thus the captures on Main can have its items.
5. A load and a replay run on after the command. Each ingestor adds its runs to its live record each `status_interval`. `GET /api/v1/loads` and `GET /api/v1/replays` on Main list the runs of all ingestors, each with its `ingestor`. A run that you start or stop shows at once: Main keeps the answer of the command until the live record has it. A stop goes to the ingestor of the run.

The answers have the `ingestor` field. Use `?instance=<ingestor_id>` to select the ingestor.

## Settings from Main

Main publishes the desired settings of the ingestors in the shared storage. Each ingestor applies them on top of its config file. Main never calls an ingestor.

| Scope | Key | Fields |
|---|---|---|
| Cluster-wide defaults | `desired/v1/<tenant>/cluster.json` | `response_mode`, `processors`, `sampling`, `service_attributes`, `self_metrics`, `telemetry` |
| Overrides of one ingestor | `desired/v1/<tenant>/ingestor/<ingestor_id>.json` | `receivers`, `destinations` and `blackholes` by name ([fields](#receivers-and-destinations-of-an-ingestor)); `self_metrics`, `telemetry` |

The precedence is: the cluster-wide defaults, then the overrides of the ingestor, then the deployment config. The fields are a closed list: the addresses, the credentials, the TLS settings, the storage, the role and the topology come only from the deployment config. An override changes only a receiver or a destination of the ingestor config or its [own logs and metrics](#own-logs-and-metrics-of-each-process), or adds a black hole. The overrides of one ingestor never change another ingestor.

1. A change gives the version that it changes (`PUT /api/v1/cluster/settings` and `PUT /api/v1/cluster/settings/{instance}`, body `{"version": n, "settings": {...}}`). Main writes version n+1 only when the stored version is n (else 409: read again). Thus two users do not lose a change.
2. Main checks the settings before it writes them: the fields of the scope, the OTTL of the processors, the sampling, the self-metric groups, the receivers and destinations of the ingestor and the tuning values.
3. Each `status_interval`, each ingestor reads the cluster-wide settings and its overrides. When their [revision](#revisions) is not the applied one, it makes the full config (deployment config plus settings), validates it, and applies it all or nothing. If a step fails, the ingestor applies the previous settings again. An ingestor never applies an older version than the one that it applied.
4. The ingestor tells the applied revision and versions, and a rejected revision with the error, in its status. It does not try a rejected version again until a new version comes, or until a reload of its config file.
5. A restarted ingestor starts with its config file and applies the newest settings in its first status step. After a reload (SIGHUP) of the config file, the ingestor applies the settings again on top of the new file.

`GET /api/v1/cluster/settings` (Cluster page, **Settings**) shows the revision and the state of each ingestor: `applied`, `pending` (the published revision is not applied yet), `rejected` (the published revision failed; the previous settings stay active), `disabled` (it uses only its config file) or `offline`. A rejected ingestor never shows as applied.

Only some users can change the settings. Set them on Main: `cluster.settings.editors` can change the settings; `cluster.settings.traffic_editors` can also change receivers, switch destinations on or off, change their signals, topics, forwarded headers and primary, and inject faults, which can stop production traffic. The names are `basic:<name>`, `oidc:<email>` or `anonymous` (no UI auth). Empty lists (the default) make the settings read-only. A change with one of these fields needs a traffic editor.

Main keeps an audit of each change for 30 days in `desired/v1/<tenant>/changes/`: the actor, the time, the scope, the version, the revision, the changed fields and the affected ingestors. The audit has no values, because settings can be sensitive. `GET /api/v1/cluster/settings/changes` lists it, newest first. It returns an error when Main cannot read a part of the audit. Set `cluster.settings.enabled: false` on an ingestor or an analyzer that must use only its config file. It tells this in its status. Main shows it as `disabled`, does not wait for it in the preflight and does not list it in the audit as affected.

An older ingestor can get settings with a field that it does not know. It rejects them, because to ignore the field would apply other settings than the published ones. An older Main does not show or replace such settings: update it.

An OpAMP server can manage a part of these settings. Main then publishes them, and they are read-only here ([OpAMP client](opamp-client.md#in-a-distributed-setup)).

### Revisions

The cluster-wide settings and the overrides of one ingestor are the settings bundle of that ingestor. The revision identifies the bundle. It is a digest (SHA-256, 32 hexadecimal digits) of the settings, thus the same settings always have the same revision.

- The Cluster page shows the first 8 characters of the revision. Point to it to see all of them.
- An ingestor that runs the published settings shows one revision, for example `8117cfab`. Else the page shows the revision that it runs and the wanted one: `8117cfab → 5d02e9a1`.
- Ingestors without overrides have the same revision. An ingestor with overrides has a different one.
- `none` (on the page: **config file only**) tells that the bundle has no settings: the ingestor uses only its config file. This is the state before the first publish.
- When you publish the same settings again, the revision does not change, and the ingestors do not apply them again.
- When you publish earlier settings again, the earlier revision comes back.

`GET /api/v1/cluster/settings` gives `want_revision` and `applied.revision` for each ingestor. The metric `otel_swissknife_settings_revision_info{revision}` of each ingestor and analyzer gives the revision that it runs.

The version is a counter of one settings document. It only controls the order: a publish must give the version that it changes, and an ingestor never applies an older version. An ingestor of release 0.2.0 tells no revision. Main then compares the versions, and the page shows `unknown` until the ingestor applies the last version. The analyzers have revisions in the same way.

### Publish and audit

A published version always has its audit, also when Main stops or the storage fails:

1. Main writes the new version and its audit in one conditional write: the settings document has the audit of its own version in `change`.
2. Then Main writes the audit record to `changes/<id>.json`. If this fails, the publish is still good. Main logs a warning, and the record stays in the settings document.
3. Each read of the changes writes the missing records again. A publish first makes sure that the record of the current version is there. If it cannot write that record, it publishes nothing.

The storage can do a write although Main gets an error (for example a timeout). After an error, Main reads the settings again and looks for its own change:

| Answer | Meaning | What to do |
|---|---|---|
| 200 | The version is published. | Nothing |
| 409 | Another change was published first. | Read the settings again and apply your change again. |
| 500, "is not published" | The write failed. A slow storage can still complete it later. | Read the settings again before you try again. |
| 500, "it is not known" | Main could not read the settings after the error. | Read the settings when the storage is back. The list of the changes tells whether the version was published. |

A version from a release before this one has no audit in its document. If its audit record failed at that time, Main cannot write it again.

### Preflight

Main cannot see the config file or the code version of each ingestor. Thus, before Main publishes cluster-wide settings, each running ingestor checks them (the preflight). The check has no side effects: it does not apply the settings, restart a component or touch the traffic.

1. Main checks the candidate on its own schema (step 2 above). Then it writes an immutable candidate to `desired/v1/<tenant>/preflight/ingestor/<id>.json`: the id, the base version, a content hash (SHA-256 of the settings), the actor, the deadline and the members. The members are the running ingestors when Main makes the candidate (instance and boot). Main reads the registry again for this, without its cache. An ingestor whose status Main cannot read is also a member. If Main cannot read the registry, it publishes nothing. Main lists the offline ingestors and the ingestors with `disable_settings` separately; it does not check them.
2. Each ingestor reads the open candidates each `cluster.commands.poll_interval` (default 1s). For a candidate that names it, it builds the full config (its deployment config, the candidate, its overrides), validates it and compiles the processors with its own code. It writes one answer to `preflight/ingestor/<id>/<instance>.<boot>.json`: the candidate id and hash, its instance and boot, its app version, a fingerprint of its local config, and the result: `ok`, `rejected` (the check failed) or `error` (it could not check, for example a storage error).
3. Main reads the answers until all members answered or `cluster.settings.preflight_timeout` (default 10s) ends. An answer counts only for the same candidate, the same hash and the boot that runs now: an answer of an older candidate or of an earlier boot does not count. Before a pass, Main reads the boots again. An ingestor that is starting answers when it can check. A member without an answer is `timed_out`. A storage error on Main stops the publish; it is never a pass.
4. Main publishes only when all members answered `ok`. Else `PUT /api/v1/cluster/settings` returns 422 with the state of each member, and nothing is published.
5. A settings editor can publish anyway: send the same body with `"force": true` and `"preflight": "<id>"`. The settings and the version must be the same as in that preflight, else Main returns 400. The UI asks for a confirmation first. The audit record has `forced`, the candidate id and the members that did not say ok.

The preflight does not replace the check when an ingestor applies a version: the ingestor checks again, and a version that it cannot apply shows as `rejected`. Thus a forced publish, or a change of the local config after the preflight, still shows the true state. The candidates and the answers are removed after 1 hour.

### Settings of the analyzers

The analyzers run the detectors. Main publishes their settings in the same way, in a separate namespace:

| Scope | Key | Fields |
|---|---|---|
| Cluster-wide defaults | `desired/v1/<tenant>/analyzer-cluster.json` | `limits`, `duplicates`, `clock_skew`, `service_attributes`, `self_metrics`, `telemetry` |
| Overrides of one analyzer | `desired/v1/<tenant>/analyzer/<analyzer_id>.json` | `limits`, `duplicates`, `clock_skew`, `self_metrics`, `telemetry` |

The rules are the same as for the ingestors: versions with 409 on a stale version, revisions, the same editors and audit, all-or-nothing apply, the previous settings stay after a rejection, and the state of each analyzer (`GET /api/v1/cluster/analyzer-settings`: applied, pending, rejected, disabled or offline). The preflight candidates are in `desired/v1/<tenant>/preflight/analyzer/`, and each running analyzer checks them. Main cannot change the infrastructure settings of an analyzer: its leases, compaction, retention, storage, identity and topology come only from its config file. PII and cardinality have no runtime settings.

On Main, the detector settings in their own pages publish to the analyzers: **Backend limits** (`PUT /api/v1/limits`), the duplicate window (`PUT /api/v1/duplicates/settings`) and the clock-skew thresholds (`PUT /api/v1/clockskew/settings`). Each page keeps the other fields and shows the state of each analyzer after the publish. `GET /api/v1/limits` on Main returns the limits of the analyzers, and the **Simulation** stage of Main uses these limits.

### Service attributes

The [service attributes](service-attributes.md) must be the same in all processes. **Service name** on the **Settings** page of Main (`PUT /api/v1/settings`) publishes them for the ingestors and then for the analyzers. Main uses them too, also after a restart. If the second publish fails, the error tells it: apply the change again.

### Own logs and metrics of each process

In **Cluster** > **Logs and metrics** (`#/cluster?tab=telemetry`), select a process: Main, an ingestor or an analyzer. The cards **Self-metrics** and **Own logs and OTLP export** then show and change the settings of that process.

- For an ingestor or an analyzer, a change is an override of that instance. It applies in one `status_interval`. The page shows its state: `pending`, `applied` or `rejected`.
- The API is `/api/v1/self-metrics` and `/api/v1/self-telemetry` with `?instance=<id>`. Without `instance`, they are for Main itself.
- To change all ingestors or all analyzers at one time, set `self_metrics` or `telemetry` in the cluster-wide settings, for example `{"telemetry": {"log_level": "debug"}}`. The fields of `telemetry` are `log_level`, `log_format`, `logs_export`, `metrics_export` and `metrics_interval`.
- The export targets stay as the config file of the process has them.

## Traffic on Main

Main receives no telemetry. Its signal pages (the rate strip, **Requests** and **Breakdown**) show the traffic of all ingestors:

1. Each `status_interval`, each ingestor writes its live record to `live/v1/<tenant>/<ingestor_id>.json` ([Findings on Main](#findings-on-main) tells what an analyzer writes). The record has the stats, the attribute catalog and the 50 newest requests of each signal. The request headers are redacted, as in the standalone role. The record has no payloads.
2. Main reads the records (at most each 5 seconds) and adds them up: `GET /api/v1/stats/{signal}`, `GET /api/v1/stats/{signal}/attributes`, `GET /api/v1/requests/{signal}` and `GET /api/v1/stats/overview`. The overview joins the destinations and the receivers of the ingestors by name: the counters add up, a destination fails when it fails on one ingestor, and a receiver runs when it runs on all ingestors that have it. The counters, the rates and the top lists add up. A merged percentile is the largest percentile of the ingestors (an upper bound).
3. Main leaves out a record that is older than 3 times `status_interval`. An ingestor removes its record when it stops. Main removes the records that are older than 24 hours, for example of a process that stopped without a clean shutdown.

Each request on Main shows its ingestor, and has an id that is unique over the ingestors. On Main, `POST /api/v1/stats/{signal}/reset` is a logical reset (see [Reset on Main](#reset-on-main)). `DELETE /api/v1/requests/{signal}` is one too.

`GET /api/v1/arrow` on Main adds up the OTel Arrow sizes and the receiver streams of all ingestors.

## Findings on Main

The detectors of Main (**Insights**: clock skew, duplicates, checks, PII, the cardinality explorer) show the findings of all analyzers, and the **Data flow** map on the Overview of Main shows the flows of all ingestors:

1. At each checkpoint, each analyzer commits a snapshot of the findings of each partition that it holds to `findings/v1/<tenant>/` ([durable findings](analyzer.md#durable-findings)). Main reads the committed snapshots only, and tells their age and the partitions that are stale, missing or bad ([On Main](analyzer.md#on-main)). The PII examples are masked, as in the standalone role. The live record of an analyzer (`live/v1/<tenant>/<analyzer_id>.json`) also has its merged findings, and Main reads the backend limits from it.
2. Each ingestor adds its pipeline map to its live record: its flows and its destinations, by name only (no endpoints, no headers).
3. Main adds them up (`GET /api/v1/checks`, `/pii`, `/duplicates`, `/clockskew`, `/cardinality`, `/cardinality/metric` and `/map`). Two analyzers can see the same metric series: Main counts it one time. The data points and the item counts add up.

On Main, the `DELETE` routes of the findings are a logical clear (see [Reset on Main](#reset-on-main)). The `PUT` routes of the detector settings publish to the analyzers (see [Settings of the analyzers](#settings-of-the-analyzers)); Main shows the settings of the first analyzer.

## Reset on Main

Main receives nothing and keeps no counters. Thus a reset on Main is logical: it changes only what Main shows. The ingestors and the analyzers keep their counters, their findings, the stats history and their self-metrics. To remove the stats history, see [Remove the stats history](#remove-the-stats-history). Main keeps the resets in `resets/v1/<tenant>/resets.json` (a write with a version check), with the actor and the time of each reset. Only `cluster.settings.editors` and `traffic_editors` can reset.

| Category | Reset on Main |
|---|---|
| Counters (requests, items, bytes, error items, refused requests, by transport and by reason) | `POST /api/v1/stats/{signal}/reset` keeps a baseline: the counters of each ingestor boot at the reset. Main shows the counters minus the baseline. A boot that started after the reset counts in full. |
| Rates | Rates come from the adjusted counters, thus they do not change. |
| Top lists, attribute catalog, last seen, history window values (history, events, p95 latency, span duration percentiles, destination failures) | Not reset. The detail tells it in `reset.not_reset`. The live records have percentiles of the history window, not cumulative buckets: a bucket baseline is not possible. |
| Findings (checks, PII, duplicates, clock skew, cardinality) | `DELETE` of the detector starts a new epoch for the signal (all signals without `?signal=`). Main hides the rows last seen before the epoch and sets `reset_at`. A row seen again shows again with its full count. |
| Pipeline map (`DELETE /api/v1/map`) and request list (`DELETE /api/v1/requests/{signal}`) | A new epoch, as for the findings: Main hides the flows last seen and the requests received before it. |
| OTel Arrow sizes (`DELETE /api/v1/arrow`) | A baseline, as for the counters: Main shows the sizes and the refused streams minus the baseline of each ingestor boot. |

A clear of the findings does not mean that an issue is resolved: it only hides the old rows on Main. The detail of a signal after a reset has `reset` with the time, the actor and `approximate`. `approximate` is true when an ingestor boot has counts from before the reset that Main cannot take off: the boot had no live record at the reset (for example, it was offline). If Main cannot read the reset record and has no earlier copy, the stats routes return an error: Main never shows the counters as if no reset happened.

## Live tails on Main

Main receives no telemetry. Its live tails (`tail-traces` and the others) show a sample of the traffic of the cluster, with no capture filter. The signal pages, the previews, the simulations, the span metrics and the flame graph use them as on a standalone process.

1. Each analyzer keeps the newest `analyzer.tail.max_items` items of each signal. In each `cluster.status_interval`, it takes at most half of that number, so that an item stays for two intervals and gets the answers of the destinations.
2. After each interval, the analyzer writes these items to one object, `recent/v1/<tenant>/<instance>.json.zst`, if they changed. Each write replaces the object. At a normal stop, the analyzer removes it.
3. Main lists the objects each 10 seconds and reads only the ones that changed. It keeps the newest items of all analyzers, at most `buffers.tail_items` for each signal.

```yaml
role: analyzer
shared_storage:
  type: file
  dir: /tmp/osk-shared
analyzer:
  tail:
    max_items: 200 # for each signal
    max_size: 1MiB # for each signal, before the compression
    # enabled: false # the live tails on Main stay empty
```

- The live tail on Main is up to 20 seconds old with the default settings. The page shows the time of the newest item.
- The live tail does not have all items. To get all items that match a filter, make a capture: the analyzers save its items before they move a checkpoint. The items of the live tail have no such guarantee.
- **Pause** and **Clear** change only the live tail of Main.
- Main removes the record of an analyzer that did not write for 24 hours.
- The cost for each analyzer is at most one PUT in each `status_interval`, and for Main one LIST and one GET for each changed record in each 10 seconds.

## Pipeline on Main

The pipeline of a distributed setup is the one of each ingestor: its receivers, transforms, sampling and destinations come from the ingestor config. The backend limits are settings of the analyzers, which run the checks. The **Pipeline** page of Main shows the pipeline of one ingestor. Select the ingestor at the top of the page.

1. Each ingestor adds the API answers of `GET /api/v1/receivers`, `/processors`, `/sampling` and `/destinations` to its live record. The answers are redacted as in the API: no header values, tokens or passwords.
2. On Main, these routes take `?instance=<ingestor_id>` (default: the first running ingestor) and return 404 for an ingestor that does not run.
3. On Main, the **Transforms** and **Sampling** stages and the answer mode (`PUT /api/v1/processors`, `/sampling`, `/settings` with `response_mode`) publish a new version of the cluster-wide desired settings, as `PUT /api/v1/cluster/settings` does: the same editors (`cluster.settings.editors`), checks and audit (see [Settings from Main](#settings-from-main)). All ingestors apply it. The UI pages keep the version of the cluster settings that they loaded, change only their field, and publish with `PUT /api/v1/cluster/settings` and that version. If an other change was published first (409), the page loads the new settings again and asks you to apply your change again. After a publish, the page shows the state of each ingestor: a version that only some ingestors applied shows how many applied it and which rejected it, with the error. The API routes read the newest version when they get the request. 
4. The **Receivers** and **Destinations** stages change the selected ingestor only, see below.

### Receivers and destinations of an ingestor

On Main, the routes that change a receiver or a destination work as in the standalone role, for one ingestor. Each one publishes a new version of the overrides of that ingestor:

| Route | Override |
|---|---|
| `PUT /api/v1/receivers/{kind}`, `POST /api/v1/receivers/{kind}/{disable or enable}` | `receivers.<kind>`: `enabled`, `max_request_size`, `max_streams`, `cors`; for Kafka `enabled`, `topics`, `encoding`, `group_id`, `initial_offset` |
| `PUT /api/v1/destinations/{name}`, `POST /api/v1/destinations/{name}/{disable or enable}` | `destinations.<name>`: `enabled`, `signals`, `primary`, `forward_headers`, `timeout`, `compression`, `retry`, `queue`, `batch`, `faults`, `routing`, `dns_interval`, `topics`, `encoding` |
| `POST /api/v1/destinations` (type `blackhole`), `DELETE /api/v1/destinations/{name}` | `blackholes.<name>`: the same fields |

- Give the ingestor in `?instance=<ingestor_id>`. You can leave it out only when one ingestor runs. Main never sends a change to more than one ingestor.
- An override has only the fields that you changed. The other fields continue to come from the ingestor config.
- The addresses, the credentials and the brokers stay locked (403), as in the standalone role.
- When an override makes a destination primary, it replaces the primary of the ingestor config.
- `DELETE` removes only a black hole that Main added (else 400). A change of that black hole after this gets 404. Disable the other destinations, or remove them from the ingestor config.
- The answer has the wanted config. The ingestor applies it in one `status_interval`. The page shows what the ingestor runs now, and the state of the change: `pending`, `applied` or `rejected` with the error.
- To go back to the ingestor config, remove the override in **Cluster** > **Settings** (`#/cluster?tab=settings`).

The **Simulation** stage works on Main: it runs the consolidated captures through the pipeline of the selected ingestor and through a draft pipeline, and sends nothing. The ingestor adds its draft YAML (`GET /api/v1/pipeline/simulate/draft`, no secrets) to its live record; on Main, `/pipeline/simulate/draft` and `POST /pipeline/simulate` take `?instance=`.

## UI refresh

The views of Main refresh at most each 5 seconds when they are live, and the **Cluster** page at its own interval (below). The data of Main comes from the shared storage, which the other processes write each few seconds: a faster refresh shows nothing new. A standalone process refreshes each view at its own rate (1 to 5 seconds).

The **Cluster** page has these refresh controls at the top right:

- **Refresh** reads the state now, also when the pages are paused. Main reads the shared storage at most each 10 seconds, so a second click in that time shows the same data.
- **Auto-refresh** is `Off`, `10s`, `30s` (the default), `1m`, `5m` or `15m`. The browser keeps the choice. The page does not offer an interval that is shorter than the heartbeat of the processes (`status_interval_ns` in `GET /api/v1/cluster`): with a `status_interval` of 60s, the shortest choice is `1m`.
- **As of** is the time when Main read the shared storage. When a refresh fails, the page keeps the data and shows the error.

The **Live** switch of the top bar stops the refresh of all pages. While it shows **Paused**, the Auto-refresh list is disabled. `Off` stops the Cluster page only. The **Logs and metrics** tab, and the state of a change that you published, refresh faster than this interval, so that you can follow a change.

## Identities

The archive keeps two identities apart. The source identity is the ingestor that received a request (`ingestor_id`, `boot_id` of the stream). The processing identity is the analyzer that holds the lease and moves the checkpoint (`analyzer` in the lease and in the checkpoint). The partitions answer shows both.

## Security

- Main shows only what the snapshots and the archive metadata hold: no telemetry payloads.
- Authenticate the UI and the API of Main ([UI authentication](ui-auth.md)).
- Give each role its own storage credentials with least privilege ([shared storage security](shared-storage.md#security)). Only Main may delete the status keys of other processes.
