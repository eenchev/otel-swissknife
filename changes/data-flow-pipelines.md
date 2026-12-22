## app

### What changed for you

- The number of flows in the Data flow card is now behind the ⓘ button.

### New

- The **Data flow** card has the switch **Include OTEL Pipeline**. It shows
  the pipeline of each signal between the receivers and the destinations: the
  transforms, the filters and the sampling in their order, with the number of
  items that each step dropped, and what each destination does before it
  sends. `GET /api/v1/map` and the MCP tool `get_pipeline_map` have the same
  data ([docs/pipeline-map.md](docs/pipeline-map.md#pipelines)).
- The boxes of the Data flow map glide to their new places when the data
  changes.

### Fixed

- Distributed setup: an analyzer with a long backlog on a very slow storage
  could stop to make progress, because one step used all its time to read the
  list of segments. It now keeps time to read the segments.
