## chart

### New

- An example for each deployment flavor, listed in the chart README: one pod
  with files, SQLite or S3, a distributed setup with static keys or with AWS
  IAM roles, ingestors on each node, a sidecar, an Ingress and a Gateway.
- `main.enabled`, `ingestor.enabled` and `analyzer.enabled`: leave a role out
  of the release, for one release for each role or cluster.
- `serviceAccount` in `main`, `ingestor` and `analyzer`: a role gets its own
  ServiceAccount, for example with its own IAM role.
- `ingestor.kind: DaemonSet`: one ingestor on each node.
- `httpRoute`: the UI on a Gateway API Gateway. The paths of `ingress` and
  `httpRoute` can also go to the `mcp` and `opamp` ports.
- `service.extraSpec`: more fields of the Service spec, for example
  `internalTrafficPolicy` or `loadBalancerSourceRanges`.
