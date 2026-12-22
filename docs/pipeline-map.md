# Pipeline map

This document tells how the proxy shows a live map of the data that goes through it.

## Purpose

In a large setup it is often not clear which service sends which data, and through which Collector. The map shows each path from the services to the receivers of the proxy, and from the proxy to the destinations. Use it to find:

- a service that stopped to send,
- a service that sends through two paths (for example direct and through a Collector), which can cause [duplicates](duplicates.md),
- an unexpected sender, SDK or receiver,
- a destination that fails or is off.

## How it works

The proxy examines each request on the inspection workers. The map does not slow down the forwarding. For each item, the proxy reads:

| Column | Source |
|---|---|
| Service | The resource attributes `service.namespace` and `service.name`, or the [service attributes](service-attributes.md) that you set. The SDK is `telemetry.sdk.language`. |
| Sender | The first product of the user agent (for example `OTel-OTLP-Exporter-Go/1.28.0` or `OpenTelemetry Collector Contrib/0.110.0`) and the host of the peer address. When the user agent is not known, the sender is the address only. For Kafka, the peer is the broker. The load generator is **synthetic data (load generator)**, and the replays and the Send tool have their names. |
| Receiver | The transport of the receiver: `grpc`, `http/protobuf`, `http/json`, `kafka`, or a protocol bridge. |
| Destination | The destinations of the proxy, with their signals and health. |

The proxy keeps one **flow** for each signal, service, SDK, sender and receiver, with the number of items and requests. A flow is **active** when it had an item in the last minute. The map keeps a maximum of 1000 flows. The proxy only counts the items of more flows.

The edges from the receivers to the destinations show the items that came in for the signals of the destination. A disabled destination has no edges. The map does not show the items that a [transform or filter](transforms-and-filters.md) removed. The proxy counts its own telemetry, but does not forward it: such a flow has `"not_forwarded": true` in the API and has no edge to a destination.

## UI

The map is the **Data flow** card of the **Overview** page. The graph has four columns: services, senders, receivers and destinations. A column with one box shows it in the middle. A column with more boxes spreads them evenly from top to bottom, so the graph is symmetrical. A thick line has more items. A dashed box or line had no items in the last minute. A red box is a failing destination. Moving dots show the live flows (not when the system asks for reduced motion). Each box shows its items, and its items per second when it is live. Select a signal to show only its flows. Click a box to show only the flows through it: the table shows only these flows, and the other lines fade. Click the box again, or **Show all**, to show all flows. The **Filter by** control has two parts: a role (Service, Sender, Receiver or SDK) and a value. Select a role, then one of its values, to show only the flows with that value. The flows change only when you select a value. The value list is off until you select a role, and it shows `any <role>` until you select a value. When a role is set, the control has a blue border. You can drag a box to another place: the lines follow it. A reload puts the boxes back. The map shows all of its boxes in a card of a fixed size (**Fit**). To zoom in or out, use **−** and **+** under the map (they zoom around the middle), or Ctrl (⌘ on a Mac) and the mouse wheel on the map, or a pinch on a touchpad (they zoom around the pointer). Only the map in the card changes size: the page does not move, and the boxes keep their places. When the map is zoomed, drag the background of the map to move it, or use one finger on a touch screen. Two fingers zoom the map. **Fit** shows all of the map again. At **Fit**, a swipe on the map scrolls the page. To move a box, drag it; on a touch screen, push and hold it, then move your finger.

The **Overview** page shows the same graph, with the five biggest boxes of each column, under **Data flow**.

The table below the graph lists the flows, with the items per second over the last 30 to 60 seconds. Click **Clear** to forget the flows.

## Configuration

The map is always on. To read the service from another resource attribute, set the [service attributes](service-attributes.md).

## API

- `GET /api/v1/map?signal=traces` gives the flows and the destinations. Without `signal`, it gives the flows of all signals.
- `DELETE /api/v1/map` forgets the flows. With `?signal=traces`, it forgets only the flows of that signal.

## MCP

The [MCP server](mcp.md) has the read tool `get_pipeline_map`, and the write tool `reset_pipeline_map`.

## Metrics

`otel_swissknife_active_services{signal}` is the number of services with an active flow. The **Pipeline map** row of the [Grafana dashboard](dashboards.md) shows it. A drop shows a service that stopped to send.
