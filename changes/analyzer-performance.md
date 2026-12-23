## app

### What changed for you

- The `file`, `s3` and `sqlite` stores and the cluster keep the captured items in a new binary format. This release does not read the captures that an older release stored: it logs a warning and leaves the data in place. To keep a capture, export it as a bundle before the update. To free the space, delete the old `captures/` folder or prefix, or the SQLite file (it also has the stats history) ([docs/storage.md](docs/storage.md#move-data-to-another-store-or-version)).
- Update Main and all analyzers together.

### New

- Analyzers process 1.4 to 1.9 times more items on the same CPU in our load test, for all four signals, and need about half of the CPU for each item ([docs/performance.md](docs/performance.md#analyzers-before-and-after)).
- Then the analyzers got faster again: about 25% to 35% less CPU for each span, data point and log record in the same load test. They inspect the received bytes without copies ([docs/performance.md](docs/performance.md#inspection-without-copies)).
- An analyzer uses all its CPU cores to decode and inspect the events.
- Stored captures load more than 2 times faster and use about a third less memory in Main.
- The proxy decodes OTLP protobuf requests faster, in all roles.
