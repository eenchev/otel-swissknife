# Transforms and filters

The proxy can change and filter data before it forwards the data. You make a chain of steps. Each step is a **transform** or a **filter**. The steps use the OpenTelemetry Transformation Language (OTTL). This is the same language that the transform processor and the filter processor of the OpenTelemetry Collector use. Thus you can copy statements and conditions from a Collector configuration.

The chain changes only the data that goes to the destinations. The stats, the checks, the cardinality explorer and the captures show the data as the proxy received it. Thus you can compare the data that came in with the data that went out.

## Steps

| Field | Function |
|---|---|
| `name` | A unique name. If you do not give a name, the proxy uses `<type>-<position>`. |
| `type` | `transform` runs the statements. `filter` removes each item for which one or more conditions are true. |
| `signal` | `traces`, `metrics` or `logs`. A step operates on one signal only. |
| `context` | The OTTL context. See the table below. The first context in each row is the default. |
| `statements` | The OTTL statements of a transform. The proxy runs them in sequence. |
| `conditions` | The OTTL conditions of a filter. |
| `enabled` | `false` keeps the step but does not run it. The default is `true`. |

| Signal | Contexts |
|---|---|
| traces | `span`, `spanevent`, `resource`, `scope` |
| metrics | `datapoint`, `metric`, `resource`, `scope` |
| logs | `log`, `resource`, `scope` |

The steps run in the sequence of the list. A filter in the `resource` context removes the full resource with all its items.

When a filter removes all the items of a span list, a data point list or a log list, the proxy also removes the empty scope and the empty resource. When a filter removes a metric's last data point, the proxy also removes the metric.

When a filter removes all the items of a request, the proxy sends nothing to the destinations. The client gets a success answer.

## Configuration

Add the steps to the `processors` section of the configuration file:

```yaml
processors:
  - name: drop-health-checks
    type: filter
    signal: traces
    conditions:
      - 'span.attributes["url.path"] == "/health"'
  - name: tag
    type: transform
    signal: traces
    statements:
      - 'set(span.attributes["deployment.environment.name"], "dev")'
```

The proxy reads the chain when it starts. An incorrect statement or condition stops the start, and the error message names the step. See the [transforms example](../examples/transforms/config.yaml).

## The UI

Open **Pipeline** from the ⚙ menu and select the **Transforms** stage:

1. Click **+ Filter** or **+ Transform** to add a step.
2. Set the name, the signal and the context in the head of the step.
3. Write one statement or condition on each line. To start from an example, select one in **add an example line**. The editor adds the line at the end.
4. To change the sequence of the steps, use **Move up** and **Move down** in the **⋯** menu of a step. **Remove** is in the same menu.
5. Click **Apply**. The new chain operates on the subsequent requests. If a step is not correct, the proxy keeps the current chain and shows the error.

Each step shows the items it examined, the items it removed and the errors.

**Save to config file** and autosave write the chain to the `processors` section of the configuration file. **Reload from file** sets the chain from the file again.

## Test on captured items

Before you apply a chain, you can test it. The test does not change the live chain or the captured items.

1. Change the draft steps.
2. Click **Simulate this change**. The **Simulation** stage of the **Pipeline** page opens with the draft steps.
3. Select the live tails or a capture.
4. Click **Run simulation**.

The **Item changes** card of each signal runs the draft steps of that signal on the 50 newest items, one item at a time. For each item, the table shows one of these results:

- **dropped**: a filter removed the item.
- **changed**: the table names the fields that changed.
- **unchanged**: no step changed the item.

A line above the table counts the results. The **Attribute changes** column shows each attribute of the item or of its resource that the draft added (+), changed (~) or removed (−). Point to a change to see the old value. The **Stages** table of the simulation shows the effect of the steps on the full pipeline. See [Pipeline simulation](pipeline-simulation.md).

To send one request through a draft chain to a backend, use the custom steps of the Composer. See [edit, resend and compose](resend-and-composer.md#custom-steps).

## Errors

If a statement or condition fails on an item, the proxy keeps the item and counts the error. The proxy also shows the last error message. This is the same as `error_mode: ignore` in the Collector.

## Limits

- The proxy supports the standard OTTL functions and converters. It does not support the functions that only the Collector's transform processor has, for example `convert_sum_to_gauge`.
- A step has one explicit context. The proxy does not find the context from the paths.
- The chain needs more CPU time for each request that it changes. When no step operates on a signal, the proxy does no conversion for that signal.

## API

| Request | Function |
|---|---|
| `GET /api/v1/processors` | The steps with their counters, and the contexts for each signal. |
| `PUT /api/v1/processors` | Replaces the chain. Body: `{"processors": [...]}`. Returns 400 if a step is not correct. |
| `POST /api/v1/processors/preview` | Runs a draft chain on captured items. Body: `{"signal", "processors", "capture", "limit", "q"}`. |

The request log shows `forwarded_items` when the chain operated on a request.
