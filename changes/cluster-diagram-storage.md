## app

### New

- The cluster diagram shows the type and the identity of the shared storage:
  for S3 the bucket, the prefix, the region and the endpoint host, never
  credentials. `GET /api/v1/cluster` has them as `storage`.
- The cluster diagram shows the processes that stopped or went away, for
  `shared_storage.show_gone` (default 1h). A process that stopped normally is
  grey, counts as `stopped` in `GET /api/v1/cluster`, and does not set the red
  dot on the **Cluster** tab
  ([docs/cluster.md](docs/cluster.md#diagram)).
- In the cluster diagram and the Data flow map, **Fit** also puts the boxes
  that you moved back.

### Fixed

- In the cluster diagram and the Data flow map, a box that you drag stays
  under the pointer when new data comes, and stays in the visible part of a
  zoomed diagram. A zoomed diagram stays in its frame when the window gets
  another size. The boxes of the cluster diagram glide to their new places.
