## app

### Fixed

- Distributed setup: the duplicate detector also finds copies that go to different analyzers, and copies that arrive before and after a restart or a takeover. The analyzers exchange the hashes of recent items through the shared storage ([docs/analyzer.md](docs/analyzer.md#duplicate-window)).
