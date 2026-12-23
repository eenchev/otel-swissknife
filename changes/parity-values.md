## app

### Fixed

- Distributed setup: the cardinality pages of Main count each metric series and attribute value one time, also when it is in more than one partition or analyzer. Before, Main showed the largest count of one partition ([docs/cluster.md](docs/cluster.md#findings-on-main)).
- Distributed setup: an analyzer finds duplicates also when the two items are in different partitions ([docs/analyzer.md](docs/analyzer.md#duplicate-window)).
- The **Simulation** stage reads the headers, the backend answers and the receive time of stored items. Before, it did so only for items in memory: not on Main, and not in the standalone role after a restart.
- The Composer, a replay and a compare put items with equal resources and scopes in one group and keep their order, also when some items are in memory and some come from the storage.
- The Collector config that Main makes has the note about the captures.
