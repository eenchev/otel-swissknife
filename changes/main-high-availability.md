## app

### New

- Main can be highly available: with `leader_election.enabled`, one replica
  leads and the others are standbys that take over in 2 to 11 seconds. A lease
  in the shared storage prevents two leaders, also with two replicas
  ([docs/high-availability.md](docs/high-availability.md)).
- A standby has no UI and no API. `leader_election.standby` sets the status
  code, the page and the content type of its answer.
- `GET /leaderz` answers 200 only on the process that serves the UI, for the
  health check of a load balancer.
- The self-metrics group `leader_election`, with its own dashboard row. A
  standby exports only its health and the state of the election.

## chart

### New

- `main.replicas`: more than one Main with a leader election. The Service of
  Main sends only to the leader.
