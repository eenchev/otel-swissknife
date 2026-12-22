## app

### What changed for you

- **Cluster** (Main) and **Health** (standalone) are now the first tab of
  the top bar. Overview stays the page that opens by default.

### New

- The Cluster page has a **Refresh** button and an **Auto-refresh** list
  (off, or 10s to 15m; 30s by default), and shows the time of its data. It
  offers no interval that is shorter than the heartbeat of the processes,
  because a faster refresh shows nothing new. `GET /api/v1/cluster` has that
  heartbeat interval as `status_interval_ns`.

### Fixed

- The buttons of the top bar have one height, and their icons are in the
  middle.
- The Cluster page shows `stale` in yellow and `offline` in red: in the
  health filter, the tiles and the tables.
- The text of a table row is on one line, also with a smaller font. The
  focus ring of a tab is not cut.
- The labels of a chart axis start in line with the title of the card. The
  axis ends nearer to the peak, and the throughput has round values with
  their unit, such as 30 KiB/s.
- On Main, the page does not flicker when you select another process in
  **Cluster › Logs and metrics** or another ingestor in **Pipeline**. The
  last content stays, and cannot change, until the new one is there.
