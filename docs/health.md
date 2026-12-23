# Health of SwissKnife

The UI keeps two subjects apart:

- **The OTLP data**: **Overview**, the signal pages, **Pipeline** and the tools of the ⚙ menu. These pages show only what passes through the pipeline.
- **SwissKnife itself**: the first tab of the top bar, before a thin line. In the standalone role it is **Health**. On Main of a [distributed setup](roles.md) it is **Cluster** (see [cluster status](cluster.md#ui)).

A red dot on the first tab shows that something there needs a look. The UI reads this state each 30 seconds. The dot shows in these conditions:

| Role | Condition |
|---|---|
| `standalone` | The process is not ready, or it did not inspect some requests. |
| `main` | An instance is stale or offline, a partition has no analyzer, the summary has an error or a warning, or the findings of a partition are stale, missing or bad. |

## The Health page

**Status** (`#/health`) has two cards. **Process** shows:

- **State**: if the process accepts data (the same as `/readyz`), or the reason why not.
- **Uptime**, **Version** and **Memory** (the resident memory on Linux, and the Go heap). The captures in memory are in the heap.
- **Not inspected**: the requests that the proxy forwarded but did not inspect, because the inspection queue was full (4,096 requests or 64 MiB). These requests are not in the statistics, the captures or the insights. The proxy forwards them as usual. The number starts at 0 when the process starts.

**Storage** shows the type of the [capture store](storage.md), the stored items and their size, the size of the [stats history](stats-history.md), and the failed writes.

**Logs and metrics** (`#/health?tab=telemetry`) changes the [self-metric groups](self-metrics.md) and the [own logs and OTLP export](operations.md#change-the-settings-while-the-proxy-runs). The changes are part of the config: save them on the **Settings** page.

## API and MCP

`GET /api/v1/health` gives the health of the process that answers:

| Field | Meaning |
|---|---|
| `ready`, `reason` | If the process accepts data, and why not. |
| `role`, `version`, `revision`, `started` | The role, the build and the start time. |
| `goroutines`, `heap_bytes`, `resident_bytes` | The use of resources. `resident_bytes` is on Linux only. |
| `inspection` | `dropped` (requests not inspected), `queue_depth` and `queue_capacity`. |

The MCP tool is `get_health`. The storage data comes from `GET /api/v1/storage` (MCP tool `get_storage`). On Main, `GET /api/v1/health` is for the Main process only: use `GET /api/v1/cluster` for the other processes.

For alerts, use the [self-metrics](self-metrics.md) and the [Grafana dashboards](dashboards.md).
