# Capture storage

A capture with `persist: true` stays after a restart. The proxy keeps it in a **store**. There are three types of store:

| Type | Where the data goes | Use it for |
|---|---|---|
| `file` (default) | One JSON file for each capture, in `<data_dir>/captures/` | A laptop or one container with a volume |
| `sqlite` | One SQLite database file | Many items. The proxy writes only the new items |
| `s3` | One object for each capture, in an S3-compatible bucket | Kubernetes without a volume, or shared access to the data |

The proxy saves the captures each `save_interval` (default 30s) and at shutdown. When a capture did not change, the proxy does not write it again. When the proxy starts, it loads the stored captures.

The [retention](retention.md) caps (`max_age` and `max_size`) apply to all types of store.

## File

```yaml
capture:
  data_dir: /var/lib/otel-swissknife
```

The file store is on when `data_dir` is set.

## SQLite

```yaml
capture:
  storage:
    type: sqlite
    sqlite_path: /var/lib/otel-swissknife/captures.db # default: <data_dir>/captures.db
```

The proxy uses a SQLite driver in pure Go. It does not need a C library. The database has an index on the capture and the time of each item.

## S3-compatible bucket

```yaml
capture:
  storage:
    type: s3
    s3:
      endpoint: http://minio:9000 # default: s3.amazonaws.com (https)
      bucket: otel-swissknife     # the bucket must exist
      prefix: dev/                # optional; objects are <prefix>captures/<id>.json
      region: us-east-1
      path_style: true            # most self-hosted servers need this
      access_key: ${env:S3_ACCESS_KEY}
      secret_key: ${env:S3_SECRET_KEY}
```

- `endpoint` is a host with an optional port, or a URL. With a host, set `insecure: true` to use `http://`.
- When `access_key` is empty, the proxy uses the `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` (or `MINIO_*`) environment variables, or the IAM role of the instance.
- The UI and the API show the secret key as `<redacted>`.
- The objects use the same format as the files of the file store.

## Data in the store

Each item has its sequence number, its capture time, the item, the request metadata, and the item as an OTLP request. With this data, you can send the items again after a restart. Record and replay will read the items in time order from all types of store.
