# Examples

| Example | What it shows |
|---|---|
| [basic-forward](basic-forward/config.yaml) | One backend; exporters get its real answer |
| [fan-out](fan-out/config.yaml) | A primary backend plus mirrors, with headers from the environment |
| [load-balancing](load-balancing/config.yaml) | A pool of collectors, from a fixed list or DNS, routed by trace ID |
| [blackhole](blackhole/config.yaml) | Accept and inspect everything, forward nothing |
| [docker-compose](docker-compose/compose.yaml) | Full demo: telemetrygen → otel-swissknife → OpenTelemetry Collector |
| [kubernetes](kubernetes/values.yaml) | Helm values for a gateway in front of a collector, with a Secret and persistence |
| [config.yaml](config.yaml) | Every config section in one file, for reference |

Run any of them with the binary:

```bash
otel-swissknife --config examples/basic-forward/config.yaml
```

Or with Docker, mounting the file. The listen addresses are given as flags
so the UI is reachable from outside the container:

```bash
docker run --rm -p 4317:4317 -p 4318:4318 -p 8080:8080 \
  -v "$PWD/examples/basic-forward/config.yaml:/etc/otel-swissknife/config.yaml:ro" \
  ghcr.io/eenchev/otel-swissknife:latest \
  --config=/etc/otel-swissknife/config.yaml --ui-listen=0.0.0.0:8080
```

The full format is in [docs/configuration.md](../docs/configuration.md). The
tests load every example (`internal/config/examples_test.go`), so they stay
valid as the format changes.
