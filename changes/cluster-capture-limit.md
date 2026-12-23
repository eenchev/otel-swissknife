## app

### New

- In a cluster, Main reads and decodes only the newest `limits.max_items` items of a capture from all analyzers together, not up to that number from each analyzer. A refresh of Main is about 3 times faster with 24 analyzers ([docs/cluster.md](docs/cluster.md#limit-of-a-capture)).

### Fixed

- In a cluster, a full capture with `stop_when_full: true` shows its first items, as in the standalone role. Before, it showed the newest items of all analyzers.
- The duplicate detector also finds log and metric duplicates whose attributes or fields are in a different order ([docs/duplicates.md](docs/duplicates.md#how-it-works)).
