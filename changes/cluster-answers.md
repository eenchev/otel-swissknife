## app

### Fixed

- Main now shows the answer of the destination for all items after another analyzer takes a partition over. Before, some items stayed `pending` and then became `unknown` ([docs/ingest.md](docs/ingest.md#delivery-results)).
- When the shared storage commits a request after its time limit, its items now show the status `error` and the reason: the ingestor refused the request. Before, they stayed `pending`.
