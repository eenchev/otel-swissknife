# Raw retention

The raw items are the spans, data points, log records and profiles of the captures and the live tails. They use much space. The raw retention caps them, so that the memory and the disk do not fill. The [stats history](stats-history.md) has its own retention, and stays much longer. There are two caps:

- **Age** (`max_age`): the proxy removes the raw items that are older than this value, in memory and in the [store](storage.md).
- **Size** (`max_size`): the store keeps the newest items of all captures together, up to this total size. It removes the oldest items first, from all captures.

Both caps always apply. The defaults are 24 hours and 1 GiB.

```yaml
storage:
  data_dir: /var/lib/otel-swissknife
  save_interval: 30s
  raw:
    max_age: 1h     # a duration: 30m, 12h, 7d
    max_size: 1GiB  # bytes, or a unit: KB, MB, GB, TB, KiB, MiB, GiB, TiB
```

## How it works

- Each 10 seconds, the proxy removes the raw items older than `max_age` from the captures and the live tails in memory.
- An imported capture (from a [bundle](bundles.md)) keeps its items: their capture times are old. The size cap still applies to it.
- The proxy applies the caps to the store each time that it saves the captures (each `save_interval`, and at shutdown).
- When the proxy starts, it does not load items that are older than `max_age`.
- The size is the size of the items before compression, plus the metadata of each capture. The segments on disk are compressed, so they are usually smaller.
- In memory, `limits.max_items` of each capture is also a limit.
- The proxy always keeps the metadata of each capture: its definition and its counters. It does not remove a capture to meet `max_size`. When the metadata alone is larger than `max_size`, the captures keep no items, and the proxy logs a warning at each save. Then increase `max_size`.
- When the proxy reads a partition of a stored capture, it reads at most `max_size` + 16 MiB of items. The manifest gives the size before the proxy reads a segment. A larger capture is not loaded: the proxy logs a warning and loads the other captures. Thus a large or wrong object cannot fill the memory.
- Expired items are hidden at once. A [segment](storage.md#segments) stays on disk until all its items are expired.
- The store keeps each capture in [partitions](storage.md#partitions), one for each instance and start. A process applies the caps only to the partitions of its own instance: it removes the items of its current partition, and whole partitions of its older starts. It never changes the partition of another instance. The size cap counts the partitions of this instance only. In a SQLite database, all partitions are of this instance.

The caps apply to all types of [store](storage.md): files, SQLite and S3-compatible buckets.

## In the UI and the API

- The rate chart shows a grey area with the text **raw data expired** for the time before the age cap. See [stats history](stats-history.md#ui).
- At the end of the item list, a note tells when the older items expired.
- The item answers (`GET /api/v1/captures/{id}/rows` and the item stream) have `raw_horizon`: the oldest capture time that the age cap keeps.
- `GET /api/v1/storage` has `raw`: `max_age`, `max_size` and `horizon`.
