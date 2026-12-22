## app

### What changed for you

- When you switch `persist` off for a capture, the next save removes its
  stored copy. Before, the capture came back at the next start, with
  `persist: true` ([docs/storage.md](docs/storage.md)).

### Fixed

- A stored item no longer keeps the status `pending` after a restart when the
  answer of the destination came after the save. If no answer came before the
  proxy stopped, the status is `unknown`.
- The retention now removes the items of older starts from a SQLite database
  without `data_dir`. Before, the database grew at each restart.
- SQLite keeps the counters of a capture without items after a restart.
- A change of `encryption_key` now writes all stored data again at the start,
  also the captures of older starts and the stats history. Before, they could
  not be read after you removed the old key
  ([docs/storage.md](docs/storage.md#encryption)).
- The stats history has the rows of the hours in which the proxy stopped.
- The file store waits for the disk at each write, and removes the temporary
  files of a write that did not finish.
