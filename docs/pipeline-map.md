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

The edges from the receivers to the destinations show the items that came in for the signals of the destination. A disabled destination has no edges. To see what a [transform or filter](transforms-and-filters.md) or the [sampling](sampling.md) removed, show the [pipelines](#pipelines). The proxy counts its own telemetry, but does not forward it: such a flow has `"not_forwarded": true` in the API and has no edge to a destination.

## UI

The map is the **Data flow** card of the **Overview** page. The graph has four columns: services, senders, receivers and destinations. The switch **Include OTEL Pipeline** adds the [pipelines](#pipelines). Click ⓘ to see the number of flows. When a box comes, goes or changes its place, the boxes glide to their new places. A column with one box shows it in the middle. A column with more boxes spreads them evenly from top to bottom, so the graph is symmetrical. A thick line has more items. A dashed box or line had no items in the last minute. A red box is a failing destination. Moving dots show the live flows (not when the system asks for reduced motion). Each box shows its items, and its items per second when it is live. Select a signal to show only its flows. Click a box to show only the flows through it: the table shows only these flows, and the other lines fade. Click the box again, or **Show all**, to show all flows. The **Filter by** control has two parts: a role (Service, Sender, Receiver or SDK) and a value. Select a role, then one of its values, to show only the flows with that value. The flows change only when you select a value. The value list is off until you select a role, and it shows `any <role>` until you select a value. When a role is set, the control has a blue border. You can drag a box to another place: the lines follow it. **Fit** or a reload puts the boxes back. The map shows all of its boxes in a card of a fixed size (**Fit**). To zoom in or out, use **−** and **+** under the map (they zoom around the middle), or Ctrl (⌘ on a Mac) and the mouse wheel on the map, or a pinch on a touchpad (they zoom around the pointer). Only the map in the card changes size: the page does not move, and the boxes keep their places. When the map is zoomed, drag the background of the map to move it, or use one finger on a touch screen. Two fingers zoom the map. **Fit** shows all of the map again, with the boxes in their first places. At **Fit**, a swipe on the map scrolls the page. A box stays in the part of the map that you see. To move a box, drag it; on a touch screen, push and hold it, then move your finger.

The table below the graph lists the flows, with the items per second over the last 30 to 60 seconds. Click **Clear** to forget the flows.

## Pipelines

Turn on **Include OTEL Pipeline** to see what the proxy does with the items between the receivers and the destinations. The boxes move apart, and one box for each signal that has flows comes between them. The browser keeps the choice.

Each box lists the steps of the signal, in the order in which they run:

1. The [transforms and filters](transforms-and-filters.md) that are on.
2. The [head sampling](sampling.md), with its percentage (traces only).
3. The [tail sampling](sampling.md) (traces only).

A number such as `−279` at a step is the number of items that the step dropped. `12 waiting` is the number of traces that wait for the decision of the tail sampling. A signal without steps goes through with no change, and its box shows `no steps`. The lines after a pipeline are thinner when its steps drop items.

The box of a destination shows what the destination does before it sends: [batching](batching.md), [fault injection](fault-injection.md) and [load balancing](forwarding.md#load-balancing). It also shows the number of items that failed.

- The captures are not in the map: they copy the items and do not change the flow.
- The proxy counts the steps for each signal, not for each service. Thus, when you filter the flows by a value, the steps show no numbers.
- **Clear** sets the numbers of the steps to 0. A new name of a step, or a new percentage of the head sampling, starts at 0.
- On a phone, the text of the map is small. Thus a list under the map shows the same steps.

## Configuration

The map is always on. To read the service from another resource attribute, set the [service attributes](service-attributes.md).

## API

- `GET /api/v1/map?signal=traces` gives the flows, the pipelines and the destinations. Without `signal`, it gives the flows of all signals.
- `pipelines` has the steps of each signal, with `type`, `name`, `kept_items`, `dropped_items` and `waiting_traces`. `steps` of a destination has what it does before it sends.
- `DELETE /api/v1/map` forgets the flows and the counts of the steps. With `?signal=traces`, it forgets only those of that signal.

## MCP

The [MCP server](mcp.md) has the read tool `get_pipeline_map` (flows, pipelines and destinations), and the write tool `reset_pipeline_map`.

## Metrics

`otel_swissknife_active_services{signal}` is the number of services with an active flow. The **Pipeline map** row of the [Grafana dashboard](dashboards.md) shows it. A drop shows a service that stopped to send. The **transforms** and **sampling** rows show the items of the steps.
