# Capture storage

A capture with `persist: true` stays after a restart. The proxy keeps it in a **store**. There are three types of store:

| Type | Where the data goes | Use it for |
|---|---|---|
| `file` (default) | A folder for each capture, in `<data_dir>/captures/`, with segments and a manifest | A laptop or one container with a volume |
| `sqlite` | One SQLite database file | A full install with no external database, and queries on the items with SQL |
| `s3` | A prefix for each capture, in an S3-compatible bucket, with segments and a manifest | Kubernetes without a volume, or shared access to the data |

Each type keeps each capture in [partitions](#partitions): one for each instance and each start of the process.

The store also keeps the [stats history](stats-history.md): the statistics of each signal, after the raw items expire.

The proxy saves the captures each `save_interval` (default 30s) and at shutdown. When a capture did not change, the proxy does not write it again. A save writes only the new items (see [Segments](#segments)). When the proxy starts, it loads the stored captures.

- When the answer of a destination comes after the save of an item, the next save adds the answer to the store. If the proxy stops before the answer comes, the item has the status `unknown` after the restart.
- When you switch `persist` off for a capture, the next save removes its stored copy. The items stay in memory until the proxy stops.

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

SQLite is a full store for one process. You do not need an external database or other infrastructure.

- The [retention](retention.md) applies to all partitions in the database. Thus SQLite does not need `data_dir` or a fixed `instance_id`.
- The database file does not become smaller when the retention removes items. SQLite uses the free space again for new items.
- One database file is for one process only. Do not share one file between processes or machines, also not on a network disk.
- The tables keep the same [partitions](#partitions) as the other stores (`parts` and `items`, with the instance and boot ids). Thus the data of each instance and start stays apart, and a later step can copy it to a central store.
- With more instances, give each instance its own database, for example `ingestor-1/otel-swissknife.db` and `ingestor-2/otel-swissknife.db`. Each database can keep the same capture id with no conflict.
- The schema version is in `PRAGMA user_version`. A newer schema than the release knows stops the start, and the proxy does not change the file.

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
    sse: aws:kms                # optional: AES256 (SSE-S3) or aws:kms (SSE-KMS)
    sse_kms_key_id: alias/osk   # optional, only with aws:kms; default: the KMS key of the bucket
```

- `endpoint` is a host with an optional port, or a URL. With a host, set `insecure: true` to use `http://`.
- When `access_key` is empty, the proxy uses the `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` (or `MINIO_*`) environment variables, or the IAM role of the instance.
- The UI and the API show the secret key as `<redacted>`.
- The objects use the same format as the files of the file store.
- `sse` asks the server to encrypt each object at rest. Without it, the default encryption of the bucket applies. For encryption before the data leaves the process, use `encryption_key` (see [encryption](#encryption)). You can use both.

## Instance identity

Each process has an identity. The store uses it to keep the data of each writer apart.

| Field | Value |
|---|---|
| `tenant_id` | `default`. There is one tenant for now. |
| `ingestor_id` | `storage.instance_id`. When it is empty, the id in `<data_dir>/instance-id`. The first start writes this file with a random id. Without `data_dir`, each start makes a new random id. The proxy never uses the host name as the id. |
| `boot_id` | A new id at each start: the UTC start time and a random part, for example `20261221T064500Z-a1b2c3`. |

```yaml
storage:
  instance_id: ingest-eu-1 # 1 to 64 letters, digits, - or _
```

- The log shows the identity at startup (`instance identity`).
- Set `instance_id` for an `s3` store without `data_dir`. Otherwise, each start is a new instance, and the [retention](retention.md) does not remove the data of the old instance.
- Give each process its own `instance_id`. Two processes with the same `instance_id` and one store are not supported.
- Each captured item in the API and the MCP tools has `stored_by` (`tenant_id`, `instance_id`, `boot_id`): the process that stored the item. An item is unique by these three ids, the capture id and its `seq`. In a distributed setup, `stored_by` is the analyzer, and `request.source` is the ingestor that received the item. The `seq` of the store is unique only in one start of one instance. Thus Main gives each item its own `seq`, and `stored_by.seq` is the `seq` in the store.

## Partitions

A **partition** is the part of a capture that one writer (one instance in one start) writes. The capture id stays the id of the logical capture. Its definition is not copied for each instance: each partition keeps the definition of its writer.

- A process writes only its own partition. It never replaces the manifest or the segments of another partition.
- A read combines the partitions of a capture: the items of all partitions, and the sums of their counters. The definition with the highest `version` is the definition of the capture.
- At a start, the proxy loads all partitions. The items from older partitions stay in their partitions. The proxy writes only its new items to its new partition. The counters in a partition count the items of its writer only, so a sum does not count an item two times.
- A delete of a capture removes all its partitions, of all instances.
- The retention removes only partitions that this instance owns: its older starts, and the data from before partitions. See [raw retention](retention.md).

## Segments

The `file` and `s3` stores keep each partition as a manifest and segments:

```text
captures/<id>/<ingestor_id>/<boot_id>/manifest.json
captures/<id>/<ingestor_id>/<boot_id>/seg-<first seq>-<last seq>.jsonl.gz
```

- A **segment** has items in the order of their sequence numbers, one JSON object on each line, compressed with gzip. A segment does not change after the proxy writes it. An item has its metadata and its OTLP data (`otlp`). It has no second copy of the content as readable JSON: the proxy makes that from the OTLP data when you read the item. Releases 0.1.x cannot show the items that a later release than 0.2.0 stored.
- The **manifest** has the capture metadata and the list of segments, with the sequence numbers, the time range, the item count and the size of each segment.
- A save writes the new items to new segments first. Then it replaces the manifest. A save that stops before the manifest leaves only segments that no manifest lists. The data that the manifest lists stays readable. The next save of the same writer removes the extra segments. The retention removes a partition of an older start that has no manifest.
- The segment names are unique in a partition, and each partition has its own folder. Thus the segments of two writers cannot have the same name.
- When the last segment is smaller than 8 MiB, the save writes it again with the new items as one new segment. Then it removes the old segment. Thus the number of segments grows with the size of the capture, not with the number of saves.
- The [retention](retention.md) caps hide expired items at once. The proxy removes a segment when all its items are expired.
- A read of a time range reads only the segments in the range. For example, a replay or a bundle of the last hour of a large capture reads only the last segments.

## Migration

Before 0.1.9, the store settings were in `capture` (`capture.data_dir`, `capture.save_interval`, `capture.retention` and `capture.storage`). Move them to the top-level `storage` section: `data_dir` and `save_interval` stay the same, `retention` is now `raw`, and the keys of `capture.storage` go directly into `storage`. The proxy does not start with the old keys.

Before partitions (0.1.9 and older), the `file` and `s3` stores kept `captures/<id>/manifest.json` and its segments. The proxy reads this layout as a partition without instance (`legacy` in the logs). It does not write to it. The retention removes it when all its items are older than `max_age`, or to meet `max_size`.

Before partitions, SQLite had the tables `captures` and `items` without instance and boot ids (schema version 0). At the first start, the proxy moves the data into the new tables, in one transaction, as the partition without instance. Back up the database before the upgrade: an older release cannot read the new schema.

The proxy does not read the format before the segments (one `<id>.json` file for each capture, before 0.1.5). To keep such a capture, load it with release 0.1.5 one time: its next save writes the segments. To move a capture from the `file` store to the `s3` store, or the other way, copy the `<id>/` folder with all its files and partitions.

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
2. Restart the proxy. It reads the data with the old key. At the start, it writes all its files again with the new key: the captures (also the partitions of older starts) and the stats history. The log then shows `wrote the stored data again with the current encryption settings`.
3. Remove the old key. If more than one instance uses the store, first restart each instance with the two keys.

To turn encryption on for data that has no encryption, also set `encryption_allow_plaintext: true` for one start, then remove it. Without it, the proxy does not load data without encryption when a key is set. Thus nobody can add data without encryption to the store. To turn encryption off, move the key from `encryption_key` to `previous_encryption_keys` for one start.

SQLite has no encryption. Use an encrypted disk for SQLite.

## Data in the store

Each item has its sequence number, its capture time, the item, the request metadata, and the item as an OTLP request. With this data, you can send the items again after a restart. Record and replay will read the items in time order from all types of store.

To see what the store holds, use `GET /api/v1/storage` or the MCP tool `get_storage`. The answer gives:

- `raw`: the [raw retention](retention.md) (`max_age`, `max_size`) and `horizon`, the oldest capture time that it keeps.
- `history`: each step of the [stats history](stats-history.md#api), with its size.

- `type`: `file`, `sqlite`, `s3`, or `memory` when there is no store.
- `encrypted`: `true` when the store writes with an encryption key.
- `writer`: the identity of this process (`tenant_id`, `ingestor_id`, `boot_id`).
- For each stored capture: `items`, `segments`, `bytes` (the stored size), and `from` and `to` (the capture times of the oldest and the newest item).
- `partitions` of each capture: the same values for each partition, with its `ingestor_id`, `boot_id`, `modified` (the last write) and `no_manifest` (a first save that did not finish).
- `error` for a capture that does not read, for example because of a wrong key.

The answer comes from the manifests (or from the SQLite rows). The proxy does not read the items for it. In the file and S3 stores, `items` can include expired items until their segment expires.
