# Capture storage

A capture with `persist: true` stays after a restart. The proxy keeps it in a **store**. There are three types of store:

| Type | Where the data goes | Use it for |
|---|---|---|
| `file` (default) | A folder for each capture, in `<data_dir>/captures/`, with segments and a manifest | A laptop or one container with a volume |
| `sqlite` | One SQLite database file | Queries on the items with SQL |
| `s3` | A prefix for each capture, in an S3-compatible bucket, with segments and a manifest | Kubernetes without a volume, or shared access to the data |

The store also keeps the [stats history](stats-history.md): the statistics of each signal, after the raw items expire.

The proxy saves the captures each `save_interval` (default 30s) and at shutdown. When a capture did not change, the proxy does not write it again. A save writes only the new items (see [Segments](#segments)). When the proxy starts, it loads the stored captures.

The [raw retention](retention.md) caps (`storage.raw.max_age` and `storage.raw.max_size`) apply to all types of store. All store settings are in the top-level `storage` section.

## File

```yaml
storage:
  data_dir: /var/lib/otel-swissknife
```

The file store is on when `data_dir` is set. The `--data-dir` flag also sets it.

## SQLite

```yaml
storage:
  type: sqlite
  sqlite_path: /var/lib/otel-swissknife/captures.db # default: <data_dir>/captures.db
```

The proxy uses a SQLite driver in pure Go. It does not need a C library. The database has an index on the capture and the time of each item.

## S3-compatible bucket

```yaml
storage:
  type: s3
  s3:
    endpoint: http://minio:9000 # default: s3.amazonaws.com (https)
    bucket: otel-swissknife     # the bucket must exist
    prefix: dev/                # optional; objects are <prefix>captures/<id>/... and <prefix>stats/...
    region: us-east-1
    path_style: true            # most self-hosted servers need this
    access_key: ${env:S3_ACCESS_KEY}
    secret_key: ${env:S3_SECRET_KEY}
```

- `endpoint` is a host with an optional port, or a URL. With a host, set `insecure: true` to use `http://`.
- When `access_key` is empty, the proxy uses the `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` (or `MINIO_*`) environment variables, or the IAM role of the instance.
- The UI and the API show the secret key as `<redacted>`.
- The objects use the same format as the files of the file store.

## Segments

The `file` and `s3` stores keep each capture as a manifest and segments:

```text
captures/<id>/manifest.json
captures/<id>/seg-<first seq>-<last seq>.jsonl.gz
```

- A **segment** has items in the order of their sequence numbers, one JSON object on each line, compressed with gzip. A segment does not change after the proxy writes it.
- The **manifest** has the capture metadata and the list of segments, with the sequence numbers, the time range, the item count and the size of each segment.
- A save writes the new items to new segments first. Then it replaces the manifest. A save that stops before the manifest leaves only segments that no manifest lists. The next start removes them.
- When the last segment is smaller than 8 MiB, the save writes it again with the new items as one new segment. Then it removes the old segment. Thus the number of segments grows with the size of the capture, not with the number of saves.
- The [retention](retention.md) caps hide expired items at once. The proxy removes a segment when all its items are expired.
- A read of a time range reads only the segments in the range. For example, a replay or a bundle of the last hour of a large capture reads only the last segments.

## Migration

Before 0.1.9, the store settings were in `capture` (`capture.data_dir`, `capture.save_interval`, `capture.retention` and `capture.storage`). Move them to the top-level `storage` section: `data_dir` and `save_interval` stay the same, `retention` is now `raw`, and the keys of `capture.storage` go directly into `storage`. The proxy does not start with the old keys.

The proxy does not read the format before the segments (one `<id>.json` file for each capture, before 0.1.5). To keep such a capture, load it with release 0.1.5 one time: its next save writes the segments. To move a capture from the `file` store to the `s3` store, or the other way, copy the `<id>/` folder with all its files.

SQLite has no segments. It keeps the stats history in the `history` table of the same database. A move from SQLite to another store type is not automatic: export the captures as [bundles](bundles.md), change the store, then import the bundles.

## Encryption

The `file` and `s3` stores can encrypt the segments and the manifests with AES-256-GCM. Each file has a random nonce and the id of its key. A changed or wrong file does not decrypt, and the proxy does not load it.

```yaml
storage:
  data_dir: /var/lib/otel-swissknife
  encryption_key: ${env:OSK_STORAGE_KEY} # base64, 32 bytes
```

Make a key with `openssl rand -base64 32`.

- Keep the key out of the config file. Use `${env:...}` or `${file:...}` ([credentials](credentials.md)). In Kubernetes, put the key in a Secret and use `extraEnv` with `secretKeyRef` in the chart.
- Keep a copy of the key in a safe place, for example a password manager or a secret manager. Without the key, the data is lost.
- The UI, the API and the config download show the keys as `<redacted>`.
- The key encrypts the data at rest. It does not protect the data in memory, in the UI or in the API.

To change the key (rotation):

1. Put the old key in `previous_encryption_keys` and the new key in `encryption_key`.
2. Restart the proxy. It reads the data with the old key. At the next save, it writes all segments of each capture again with the new key.
3. When each capture has saved one time, remove the old key.

To turn encryption on for data that has no encryption, also set `encryption_allow_plaintext: true` for one save, then remove it. Without it, the proxy does not load data without encryption when a key is set. Thus nobody can add data without encryption to the store. To turn encryption off, move the key from `encryption_key` to `previous_encryption_keys` for one save.

SQLite has no encryption. Use an encrypted disk for SQLite.

## Data in the store

Each item has its sequence number, its capture time, the item, the request metadata, and the item as an OTLP request. With this data, you can send the items again after a restart. Record and replay will read the items in time order from all types of store.

To see what the store holds, use `GET /api/v1/storage` or the MCP tool `get_storage`. The answer gives:

- `raw`: the [raw retention](retention.md) (`max_age`, `max_size`) and `horizon`, the oldest capture time that it keeps.
- `history`: each step of the [stats history](stats-history.md#api), with its size.

- `type`: `file`, `sqlite`, `s3`, or `memory` when there is no store.
- `encrypted`: `true` when the store writes with an encryption key.
- For each stored capture: `items`, `segments`, `bytes` (the stored size), and `from` and `to` (the capture times of the oldest and the newest item).
- `error` for a capture that does not read, for example because of a wrong key.

The answer comes from the manifests (or from the SQLite rows). The proxy does not read the items for it. In the file and S3 stores, `items` can include expired items until their segment expires.
