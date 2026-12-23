## app

### New

- `DELETE /api/v1/stats/history` and the MCP tool `delete_stats_history` now also work on Main: they remove the stats history of all ingestors and analyzers. With one S3 policy for each role, let the ingestors and the analyzers read `resets/v1/<tenant>/history.json` ([docs/cluster.md](docs/cluster.md#remove-the-stats-history)).
- `GET /api/v1/sampling` on Main shows the sampling counters of all ingestors, added up.

### Fixed

- A settings change or a reload that does not change the sampling no longer sets the sampling counters to zero, and no longer decides the waiting traces too early.
- Main shows the destination histograms only when the self-metric group `destination_histograms` is on, as the standalone role does. It adds the histograms of all ingestors.
- On Main, a failed action gives the same status code and error text as the standalone role. The ingestor is in the new field `ingestor`.
- On Main, a load or a replay shows in the list immediately after its start and its stop.
- The answer to a stop of a load or a replay tells `stopped`, not `running`.
- The removal of the stats history also removes the counts of the last minute, which stayed in the totals.
- On Main, an unknown destination and an incorrect backend compare give the error text of the standalone role.
- On Main, a backend compare can take 2 minutes, as in the standalone role, and does not stop the other commands of that ingestor. The items that are too large for the command count as skipped.
