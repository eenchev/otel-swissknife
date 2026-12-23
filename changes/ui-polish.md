## app

### New

- **Items** and **Requests** use the full width of the page. The detail opens
  next to the list only when you select a row, and has a **✕** button
  ([docs/ui-and-api.md](docs/ui-and-api.md)).
- The UI is tidier on desktop and phone: a transform step is a smaller card
  with its signal and context in the head, the forms of destinations, limits
  and replay are shorter, and **Pipeline** and **Send a sample** show their
  name. Counts have a thousands separator (`1,000/5,000`) and durations are
  short (`2m`, not `2m0s`).

### Fixed

- An open request stays open when newer requests push it out of the list.
