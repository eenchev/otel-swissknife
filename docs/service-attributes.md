# Service attributes

This document tells how to read the service of an item from a resource attribute other than `service.name`.

## Purpose

Some apps do not set `service.name`. They put the name of the service in another resource attribute, for example `app.name` or `k8s.deployment.name`. Then the proxy shows all their data as one service with no name. Set the service attributes to read the service from these attributes.

## How it works

`service_attributes` is a list of resource attribute keys, in order. For each item, the proxy uses the value of the first key that the resource has (with a value that is not empty). When the resource has none of the keys, the proxy uses `service.name`. Thus `service.name` is always the last fallback. An empty list means `service.name` only (the default).

The service attributes apply to all the places that show or use the service of an item:

- the [pipeline map](pipeline-map.md) and the **Breakdown** view,
- the capture filter field `service` and the item list,
- the [checks](checks.md), [PII](pii.md), [clock-skew](clock-skew.md) and [duplicate](duplicates.md) findings,
- the `service` routing key of [load balancing](forwarding.md), and the [capture bundles](bundles.md).

These do not change, because they follow the OpenTelemetry Collector: the `missing_service_name` check, the [span-metrics preview](span-metrics.md), the [tail-sampling simulator](tail-sampling.md) and the capture filter field `resource.service.name`.

A change applies to new items only. The items that the proxy has already counted keep their service.

## Configuration

```yaml
service_attributes: [app.name, k8s.deployment.name]
```

In the UI, open **Settings** from the ⚙ menu. In **Service name**, type the keys, separated by commas, and click **Apply**. The hint shows the order that applies. Save the config to keep the change after a restart. See [configuration](configuration.md).

## API

- `GET /api/v1/settings` gives `service_attributes` (`null` when only `service.name` is used).
- On Main, the change gives the error 400: the attributes apply where the items are read. Set `service_attributes` in the config of each ingestor and analyzer.
- `PUT /api/v1/settings` with `{"service_attributes": ["app.name"]}` sets them. An empty list goes back to `service.name` only. A body without `service_attributes` keeps them.

## MCP

The [MCP server](mcp.md) has the read tool `get_settings` and the write tool `update_settings`.
