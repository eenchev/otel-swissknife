## app

### New

- SwissKnife can get a part of its config from an OpAMP server, with the
  standard protocol. It is off by default: turn it on with
  `opamp.client.enabled` in the config file. A config is applied all or
  nothing, and the server gets the status and the effective config
  ([docs/opamp-client.md](docs/opamp-client.md)).
- In a distributed setup, the Main that leads is one agent for the complete
  cluster. It publishes the config to the ingestors and the analyzers.
- The settings that the OpAMP server manages are read-only in the UI, the API
  and the MCP tools.
- `GET /api/v1/opamp/client`, the MCP tool `get_opamp_client`, a card on the
  Settings page, and the opt-in self-metrics group `opamp_client` with its own
  dashboard row.
- The Agents page can send a config to another SwissKnife.

### Fixed

- In a distributed setup, the Duplicates and Clock skew views show the
  settings that the analyzers use, not the default ones.
