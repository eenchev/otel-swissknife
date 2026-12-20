# Storage retention

The proxy can keep captures with `persist: true` in a [store](storage.md). Retention caps the stored data, so that the disk does not fill. There are two caps:

- **Age** (`max_age`): the proxy does not keep items that are older than this value.
- **Size** (`max_size`): the proxy keeps the newest items of all captures together, up to this total size. It removes the oldest items first, from all captures.

Both caps always apply. The defaults are 7 days and 1 GiB.

```yaml
capture:
  data_dir: /var/lib/otel-swissknife
  save_interval: 30s
  retention:
    max_age: 7d     # a duration: 30m, 12h, 7d
    max_size: 1GiB  # bytes, or a unit: KB, MB, GB, TB, KiB, MiB, GiB, TiB
```

## How it works

- The proxy applies the caps each time that it saves the captures (each `save_interval`, and at shutdown).
- When the proxy starts, it does not load items that are older than `max_age`.
- The size is the size of the items before compression, plus the metadata of each capture. The segments on disk are compressed, so they are usually smaller.
- The caps apply to the files only. In memory, `limits.max_items` of each capture is the limit.
- The proxy always keeps the metadata of each capture: its definition and its counters. It does not remove a capture to meet `max_size`. When the metadata alone is larger than `max_size`, the captures keep no items, and the proxy logs a warning at each save. Then increase `max_size`.
- When the proxy reads a stored capture, it reads at most `max_size` + 16 MiB of items. The manifest gives the size before the proxy reads a segment. A larger capture is not loaded: the proxy logs a warning and loads the other captures. Thus a large or wrong object cannot fill the memory.
- Expired items are hidden at once. A [segment](storage.md#segments) stays on disk until all its items are expired.

The caps apply to all types of [store](storage.md): files, SQLite and S3-compatible buckets.
