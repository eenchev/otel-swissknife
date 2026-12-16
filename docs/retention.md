# Storage retention

The proxy can keep captures on disk (`capture.data_dir`, and `persist: true` on a capture). Retention caps the stored data, so that the disk does not fill. There are two caps:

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
- The size is the size of the capture files on disk. The file of each capture has a small header, and the header is part of the size.
- The caps apply to the files only. In memory, `limits.max_items` of each capture is the limit.

The same retention settings will apply to the SQLite and S3-compatible storage when they are added.
