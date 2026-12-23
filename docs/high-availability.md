# High availability of Main

In a [distributed setup](roles.md), Main can run as more than one replica. One replica is the **leader**: it has the UI, the API and the work of Main. The other replicas are **standbys**. When the leader stops, a standby becomes the leader.

One replica is the default, with no election. The ingestors and the analyzers do not need Main: they receive, forward and capture telemetry also while no Main leads.

```yaml
role: main
shared_storage:
  type: s3
  s3: { bucket: otel-swissknife }
cluster:
  leader_election:
    enabled: true
    check_interval: 2s      # renew or look at the lease (500ms to 1m)
    check_timeout: 1s       # limit of one request (100ms to less than check_interval)
    failure_threshold: 3    # missed checks before a standby takes over (2 to 20)
    standby:
      status: 503           # 200 to 599
      page: ""              # empty: a short HTML page; ${file:/path} reads a file
      content_type: text/html; charset=utf-8
    # pod_label: otel-swissknife.io/leader   # Kubernetes; the Helm chart sets it
```

Give all replicas the same configuration, but not the same `instance_id`. Without `instance_id`, each process makes its own id.

## Election

The replicas share only the [shared storage](shared-storage.md). They do not connect to each other. The leader has a lease: the object `leader/v1/<tenant>/main.json`.

1. A free lease is taken with a conditional write. The storage accepts only one of the writers.
2. The leader renews the lease each `check_interval`.
3. A standby reads the lease each `check_interval`. When the lease did not change for `failure_threshold` × (`check_interval` + `check_timeout`), the standby takes it. The default is 9 s.
4. A leader that cannot renew the lease stops earlier, after 4/5 of this time (7.2 s).

No process compares its clock with the clock of a different process.

### No split brain

The storage is the only judge. Thus the count of replicas can be even or odd, and two replicas are sufficient. A vote of the replicas would be worse for two: when one stops, the other one has no majority and cannot lead.

A leader that is slow, paused or cut off cannot do damage when it comes back:

- It stops to lead before a standby can take the lease. Its UI and API then answer as a standby.
- It cannot start a write to the shared storage after its lease. A write that is in progress at the end of the lease is cancelled.
- The settings and the capture catalog are written only over the version that the writer read. A late write cannot replace a change of the new leader.
- Each command has the number of its leader (`leader_epoch`). An ingestor or an analyzer reads the lease and refuses a command of an earlier leader.

One case stays: a write that was already on its way when the lease ended. The storage accepts it only if nobody changed the same object since then. It is then a normal change that a user made just before the failover.

### Failover times

| Event | Time without a leader (default values) |
|---|---|
| Normal stop, for example a rollout | At most `check_interval` (2 s), and the start of Main |
| The leader crashes and Kubernetes starts its container again at once | The start of the container and of Main, usually 2 s to 4 s |
| The leader crashes, hangs or loses the storage | 9 s to 11 s after its last renewal, and the start of Main |
| The storage fails for all replicas for more than 7 s | No replica leads. When the storage operates again, a replica leads after its next check |

The start of Main takes less than a second with a small shared storage. It takes longer with many captured items.

For a faster failover, decrease the three values. The storage must then answer in less time: when it is slower than `check_timeout`, the leader changes often. Each replica makes one request each `check_interval`. With the default values, the leader makes approximately 1.3 million writes in a month.

### One replica

With one replica, keep `leader_election` off. This is the default. Main then does not elect: it makes no requests for a lease, starts at once, and keeps its UI while the storage fails. Its UI and its metrics show nothing about a leader.

With the election on, one replica has these differences:

| Event | Election off | Election on |
|---|---|---|
| Normal restart | The start of Main | The same. In a rollout, at most `check_interval` (2 s) more |
| Crash in Kubernetes | The start of Main | The same: the new container knows that the process before it in its pod ended, and takes the lease at once |
| Crash outside Kubernetes | The start of Main | The new process waits for the old lease, at most 11 s |
| The storage fails for more than 7 s | The UI stays, with the data that Main has | The UI is away until the storage operates again |

The last two are necessary: Main cannot know if there is a different leader.

## Compared with Prometheus Universal Exporter

The names and the default values are from the allocator of Prometheus Universal Exporter:

| Flag of the exporter | Setting here | Default |
|---|---|---|
| `--peers.check-interval` | `check_interval` | `2s` |
| `--peers.check-timeout` | `check_timeout` | `1s` |
| `--peers.failure-threshold` | `failure_threshold` | `3` |
| `--peers.snapshot-timeout` | None. A standby copies nothing from the leader: a new leader reads its state from the shared storage | |
| `--peers`, `--peers.self` | None. The replicas do not call each other | |

The method is different. The instances of the exporter call each other, and the lowest live address leads. When a network failure separates them, each part has a leader. A lease in the storage does not have this problem.

`failure_threshold: 1` is not permitted, because one slow request would stop the leader.

## Load balancer

`GET /leaderz` on the UI address tells a load balancer where to send the traffic. It needs no sign-in.

| Process | `/leaderz` | `/readyz`, `/livez` | Other paths of the UI address |
|---|---|---|---|
| Leader | 200 | 200 | The UI and the API |
| Standby | 503 | 200 | The standby page with `standby.status` |

A Main without `leader_election` and a `standalone` process answer 200.

- Use `/leaderz` as the health check. A load balancer that can check only `/` can use `standby.status` in place of it: any status that it does not accept as healthy.
- A path below `/api/` answers JSON with the same status. The MCP server then gives an error to its client.
- The default page loads itself again after 5 s. Thus a browser shows the UI when the replica leads.

An example for HAProxy:

```haproxy
backend osk_main
  option httpchk GET /leaderz
  default-server inter 1s fall 2 rise 1 on-marked-down shutdown-sessions
  server main-a 10.0.0.11:8080 check
  server main-b 10.0.0.12:8080 check
```

## Metrics

A standby has a metrics endpoint, on the same address, path and [authentication](self-metrics.md#authentication-of-the-metrics-path) as the leader. It shows only its version, its role, the election and the Go runtime. The leader has all metrics of Main.

| Metric | Meaning |
|---|---|
| `otel_swissknife_leader_leading` | 1 on the leader, 0 on a standby |
| `otel_swissknife_leader_epoch` | The number of the leader. Each new leader has a higher number |
| `otel_swissknife_leader_lease_age_seconds` | The time since the last good renewal, as this replica sees it |
| `otel_swissknife_leader_changes_total` | New leaders that this replica saw |
| `otel_swissknife_leader_errors_total` | Failed requests for the lease |

They are in the group `leader_election`. They exist only with `cluster.leader_election.enabled`. For an alert, use `sum(otel_swissknife_leader_leading) < 1`.

The [Cluster page](cluster.md#diagram) and `GET /api/v1/cluster/instances` show each replica (`details.main.standby` and `details.main.leader_epoch`).

## Kubernetes

Set `main.replicas` in the distributed mode of the Helm chart:

```yaml
mode: distributed
main:
  replicas: 2
```

- With more than one replica, the chart sets `cluster.leader_election.enabled` and `cluster.leader_election.pod_label`. Put your other settings in `main.config.cluster.leader_election`.
- With `main.existingConfigMap`, the chart cannot change the config. Set `cluster.leader_election.enabled: true` and `cluster.leader_election.pod_label: otel-swissknife.io/leader` in that ConfigMap. If not, all replicas lead, and the Service has no endpoint.
- The leader puts the label `otel-swissknife.io/leader: "true"` on its own pod. The Service of Main selects this label. Thus the Service, the Ingress, the MCP server and OpAMP always go to the leader.
- For this label, the chart adds a Role that permits `patch` on the pods of the namespace, and it mounts the service account token in the pods of Main. Give Main its own `serviceAccount`, so that the other roles do not get this right.
- All pods are ready, also the standbys. Thus a rollout and the health in Argo CD or Flux operate as usual.
- The headless Service `<release>-otel-swissknife-main-replicas` has all pods. The ServiceMonitor uses it, thus Prometheus collects the metrics of each replica. A load balancer outside the cluster can use it with `/leaderz`.
- For the change from one replica to more, use a quiet time: the old pod runs without an election and overlaps with the new ones for some seconds.
- When the node of the leader stops or loses its network, a standby on another node leads after the usual time. But the old pod keeps its label until Kubernetes marks the node as not ready, usually after 40 s to 50 s. Until then, some connections to the Service go to the old pod and fail. Put the replicas on different nodes with `main.affinity` or `main.topologySpreadConstraints`.

See [values-ha.yaml](../examples/distributed/values-ha.yaml).

## What a failover changes

A new leader starts as Main starts, and reads its state from the shared storage:

- These stay: the captures and their items, the findings, the settings of the ingestors and the analyzers, the audit, and the statistics.
- The leader writes changed captures to the storage each `status_interval` and at a normal stop. A capture that you made in the last interval before a crash can be lost.
- Imported bundles, and changes to the settings of Main that are not in its configuration file, are lost. Each replica has its own file: change the file of all replicas.
- With OIDC sign-in, set the same `session_secret` in all replicas. If not, the users must sign in again.
- An action in progress (a send, a test, a compare) gives an error. Start it again. Loads and replays continue on their ingestor.
- OpAMP listens only on the leader. The agents connect again to the new leader.
- The [OpAMP client](opamp-client.md#in-a-distributed-setup) runs only on the leader. For the OpAMP server, the new leader is the same agent with the same config.

## Troubleshooting

- **No replica leads, and the lease errors go up**: the storage does not answer in `check_timeout`, or the credentials do not permit it. Main needs read and write access to `leader/v1/<tenant>/`. The ingestors and the analyzers need read access.
- **The leader changes often**: look at `otel_swissknife_leader_lease_age_seconds`. Increase `check_timeout` and `check_interval`.
- **The Service has no endpoint**: look for `leader election: the pod label` in the log. The service account must have the right to patch pods. With your own ConfigMap, see [Kubernetes](#kubernetes).
- Do not delete the lease object. When it is not there, a standby becomes the leader at once, and the old leader stops only at its next renewal.
