# Record and replay

Replay sends the items of a capture again. Use it to test a backend or a pipeline with real traffic that you recorded before, for example after a change to a transform, a sampling policy or a backend.

## Record

A capture records the items that match its filter (see [Capture](capture.md)). Items stay in memory, in the capture buffer. To keep them after a restart and for a longer time, set `persist: true` on the capture and configure a store: a file, SQLite or S3 (see [Capture storage](storage.md)). The store keeps the items for the retention time (see [Retention](retention.md)).

## Replay

In the UI, open **Send a sample** from the ⚙ menu and select the **Replay** tab. Select the capture. Set the options and click **Start replay**. The panel shows each replay of the capture with its progress. Click **Stop** to stop a running replay. On the **Items** view, **Replay** in the **⋯** menu of a capture opens this tab with that capture.

| Option | Default | What it does |
|---|---|---|
| Target | the proxy pipeline | A configured destination, or the proxy pipeline. The pipeline sends to all enabled destinations, with the transforms and the counters. Replayed requests are not captured again. |
| Items from | memory | `memory`: the capture buffer. `store`: all items in the capture store, also after a restart. Only for a capture with `persist: true`. |
| Speed | 1 | 1 sends at the original timing. 10 sends 10 times faster. An empty field (0 in the API) sends as fast as possible. |
| Rate limit | empty (no limit) | The maximum number of requests per second. |
| Passes | 1 | The number of times to send all items. **loop until stopped** (0 in the API) sends again and again until you stop the replay. In a distributed setup, the replay also stops when [Main is gone](cluster.md#runs-on-an-ingestor). |
| Move timestamps to now | on | Adds to each timestamp the time between the capture and the send. Thus a backend accepts old data as new data. |
| New ids | off | Gives each pass new trace and span ids. Spans of one trace keep one new trace id. Logs keep their link to the spans. |

Items that came in one export request are sent again as one request. Replay sends to the destinations of the configuration file only (see [Config reload and endpoint lock](config-reload.md)).

## API

- `POST /api/v1/replays` starts a replay. The body is the spec:

  ```json
  {"capture": "tail-traces", "source": "memory", "destination": "backend",
   "speed": 1, "rate": 0, "loops": 1, "time_shift": true, "new_ids": false,
   "from": "2026-12-16T10:00:00Z", "to": "2026-12-16T11:00:00Z"}
  ```

  `from` and `to` are optional. They select the items by capture time. Without `destination`, the replay goes through the proxy pipeline.
- `GET /api/v1/replays` lists the replays, newest first (the last 20).
- `GET /api/v1/replays/{id}` gives one replay: `state` (`running`, `done`, `stopped` or `failed`), `pass`, `requests`, `items`, `errors` and the last `error`.
- `POST /api/v1/replays/{id}/stop` stops a replay.

A send that fails is counted in `errors`, and the replay continues. At shutdown, the proxy stops all replays.
