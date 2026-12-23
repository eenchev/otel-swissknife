## app

### Fixed

- The proxy accepts the remote write of a real Prometheus server again. It
  refused each request that has the header `Content-Encoding: snappy` with
  400 ([docs/protocol-bridges.md](docs/protocol-bridges.md)).
