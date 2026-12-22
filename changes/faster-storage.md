## app

### What changed for you

- Stored captures keep each item one time, as OTLP data, without the second
  copy as readable JSON. They are about 27% smaller. This release reads all
  older captures, and 0.2.0 reads the new ones. Releases 0.1.x cannot show
  the new items after a downgrade.
- The proxy sets the Go memory limit to 90% of the memory limit of its
  container. Set `GOMEMLIMIT` to use another value
  ([docs/operations.md](docs/operations.md)).

### New

- An ingestor writes fewer and larger segments to the shared storage. In a
  test with 600 requests each second and 32 partitions, it made 12 times
  fewer writes, and the slowest 5% of the requests got their answer in less
  than half the time
  ([docs/shared-storage.md](docs/shared-storage.md#number-of-storage-calls)).
- Main does not load the stored captures again when they did not change.
- The proxy uses less CPU and memory to decompress requests, to compress
  answers, and to read and write OTLP/JSON.
