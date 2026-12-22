# Profiles

OTEL SwissKnife receives, forwards and captures OTLP **profiles**. Profiles is the fourth OTLP signal. It is still in development. The protocol version is `v1development`.

A profile is a set of samples of one sample type, for example `cpu` in `nanoseconds` or `alloc_space` in `bytes`. Each sample has a call stack and a value. The strings, functions, locations, stacks and attributes of all profiles of one request are in one shared **dictionary**.

## Receive

| Transport | Path |
|---|---|
| gRPC | `opentelemetry.proto.collector.profiles.v1development.ProfilesService/Export` |
| OTLP/HTTP protobuf and JSON | `POST /v1development/profiles` |
| Kafka | the `profiles` topic (default `otlp_profiles`), or `topics.all` |

The receivers need no configuration for profiles. The gRPC and HTTP receivers always accept them.

A Collector writes the resource and scope attributes as references to the string table of the dictionary. The proxy shows the strings.

## Forward

A destination sends profiles only when its `signals` list has `profiles`. The default list of a destination has traces, metrics and logs, because most backends refuse profiles. A Collector accepts profiles only with the feature gate `service.profilesSupport`. A black hole takes all four signals.

```yaml
destinations:
  - name: profiles-backend
    endpoint: collector:4317
    protocol: grpc
    signals: [profiles]
```

- The gRPC destination calls the `ProfilesService`. The HTTP destination posts to `<endpoint>/v1development/profiles`.
- The proxy forwards the bytes of the request with no change.
- **Batching** works for profiles. A batch has the profiles of many requests in one request. The proxy merges their dictionaries into one dictionary and moves the indices of each profile.
- **Load balancing** routes profiles by `service.name`. Profiles have no trace ID.
- If the backend does not accept profiles, it answers with an error (for example gRPC `Unimplemented` or HTTP 404). The request record shows this answer. Remove `profiles` from the `signals` of that destination.

## Capture and filter

The **Profiles** page has the same views as the other signals, and a **Flame graph** view (see [Flame graph](#flame-graph)). The live tail has the id `tail-profiles`.

A profile item has these filter fields, in addition to `service`, `type`, `scope.name`, `scope.version`, `resource.<key>`, `scope.attributes.<key>` and `attributes.<key>`:

| Field | Value |
|---|---|
| `name` | The sample type and its unit, for example `cpu/nanoseconds`. |
| `type`, `sample_type` | The sample type, for example `cpu`. |
| `sample_unit` | The unit of the sample values, for example `nanoseconds`. |
| `profile_id` | The profile ID, in hex. |
| `function` | A function name in a stack of the profile. A rule matches if one of the functions matches. |
| `samples` | The number of samples. |
| `duration` | The duration of the profile, in milliseconds. |
| `original_payload_format` | The format of the original payload, for example `pprof`. |

Example: keep the profiles that have a frame of `encoding/json.Unmarshal`.

```yaml
captures:
  - name: json parsing
    signal: profiles
    match:
      - { field: function, op: eq, value: encoding/json.Unmarshal }
```

Capture sampling mode `trace` is not available for profiles. Use `percent`.

The item detail shows the sample type (for example `cpu/nanoseconds`), the period, the number of samples and the sum of the values. The **Flame graph** view of the item shows its functions. The API answer of the item also has the ten leaf functions with the highest self value (`top_functions`).

## Flame graph

The **Flame graph** view merges the stacks of the profiles of one capture, for one sample type. The capture picker selects the capture: the live tail by default. The chart above the view shows the samples per second of all profiles that the proxy received, and the samples per profile (see [rate chart](rate-chart.md)). The view has four modes, as in the Grafana profiles explorer:

- **Top table**: the functions, highest self value first.
  - **Self** is the value of the samples where the function is the leaf frame.
  - **Total** is the value of the samples that have the function anywhere in the stack. A recursive function counts one time for each stack.
- **Flame graph**: one row for each stack depth, with the root at the top. The width of a frame is its part of the total. The functions of one package have the same color.
- **Both**: the table and the flame graph side by side. This is the default. When the view is narrow (for example, in the item detail panel), the table is above the graph.
- **Sandwich**: the callers of one function above it, and its callees below it. With no chosen function, it shows the top function of the table.

To examine the graph:

1. Move the pointer on a frame, or go to it with the Tab key, to see its full name, total and self value.
2. Click a frame to zoom on it. The text below the graph then shows the name of the zoomed frame. Click the zoomed frame again, an ancestor, or **Reset zoom** to zoom out.
3. Type in **Search functions** to highlight the frames that match. The table shows only the functions that match.
4. Click a function in the table or a frame in the graph to choose it. The other frames fade. Select **Sandwich** to see its callers and callees.

The item detail of a profile has a **Flame graph** view too. It shows the stacks of only that profile.

The proxy leaves out the frames under 0.05% of the total value, so a large profile stays small. The function table of the view comes from these frames.

The API is `GET /api/v1/profiles/flame`. The query parameters are `capture` (default `tail-profiles`), `sample_type` (default: the most common one) and `seq` (one captured item; default: all items). The answer has `frames` in depth-first order. Each frame has `name`, `depth`, `self` and `total`. The parent of a frame is the last frame before it with a smaller depth. The root frame (`total`, depth 0) has the sum of all samples. A stack can have 1024 frames at most: the frames of a deeper stack end in one `(truncated)` frame.

`GET /api/v1/profiles/functions` gives the function table of all frames. The query parameters are `capture`, `sample_type` and `limit` (default 100).

## Other features

| Feature | Profiles |
|---|---|
| Stats, request records, Breakdown | Yes. Top names are the sample types. |
| Checks and backend limits | Yes, for the resource and the profile attributes. |
| PII scanner | Yes, for the attributes. The proxy cannot redact profiles. |
| Clock-skew detector | Yes, with the time of the profile. |
| Duplicate detector | Yes, by profile ID. Profiles without an ID are not checked. |
| Pipeline map | Yes. |
| Edit, resend, Composer, load generator, replay | Yes. The Composer has a `cpu` template. |
| Transforms and filters (OTTL) | No. The proxy refuses a step for profiles. |
| Forwarding sampling | No. It is for traces only. |
| OTel Arrow | No. OTel Arrow has no profiles. An `arrow` destination refuses `profiles` in `signals`, and its default signals are traces, metrics and logs. |

## MCP

All MCP tools with a `signal` argument accept `profiles`. The tool `get_profile_functions` gives the function table of the captured profiles. The tool `get_profile_flame` gives the flame graph, of all items or of one item. See [MCP server](mcp.md).

## Try it

1. Start the proxy with [examples/profiles/config.yaml](../examples/profiles/config.yaml).
2. Send synthetic profiles: `otel-swissknife loadgen -signals profiles`.
3. Open the **Profiles** page and select **Flame graph**.
