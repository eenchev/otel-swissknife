import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { SpanMetricsResult, SpanMetricsSeries } from "../lib/spanMetricsTypes";
import { bucketText, EMPTY_FORM, SpanMetrics, toSettings } from "./spanMetrics";
import { isGlob, toDimensions } from "./spanMetricsDims";
import { Result } from "./spanMetricsParts";
import { pick } from "../testPick";

const result: SpanMetricsResult = {
  calls_metric: "traces.span.metrics.calls",
  duration_metric: "traces.span.metrics.duration",
  unit: "ms",
  histogram_type: "explicit",
  dimensions: ["service.name", "span.name", "http.route"],
  bounds: [2, 4],
  spans: 3,
  calls: 3,
  errors: 1,
  series_count: 2,
  time_series: 3,
  truncated: true,
  warnings: ["dimension user has 900 distinct values"],
  series: [],
  yaml: "connectors:\n  spanmetrics: {}\n",
};
const series: SpanMetricsSeries = {
  values: ["checkout", "GET /cart", null],
  resources: 2,
  calls: 2,
  errors: 1,
  error_rate: 0.5,
  sum: 5,
  p50: 2.5,
  p95: 3.9,
  p99: 3.98,
  bucket_counts: [1, 1, 0],
};
result.series = [series];

const captures = {
  captures: [
    { id: "tail-traces", name: "", tail: true },
    { id: "c1", name: "errors", tail: false },
  ],
};

describe("SpanMetrics", () => {
  it("sends the settings and shows the series", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        const body = url.includes("/spanmetrics") ? result : captures;
        return Promise.resolve(new Response(JSON.stringify(body)));
      }),
    );
    render(<SpanMetrics />);
    await screen.findAllByText(/^errors ·/);
    pick(screen.getByLabelText("Capture Spans"), "c1");
    fireEvent.input(screen.getByLabelText("Namespace"), { target: { value: "spans" } });
    fireEvent.input(screen.getByLabelText("Buckets"), { target: { value: "2, 4" } });
    pick(screen.getByLabelText("Unit"), "s");
    fireEvent.click(screen.getByLabelText("Add dimension to Extra dimensions"));
    fireEvent.click(screen.getByLabelText("Add dimension to Extra dimensions"));
    fireEvent.click(screen.getByLabelText("Add dimension to Extra dimensions"));
    fireEvent.input(screen.getByLabelText("Extra dimensions 1: name or glob"), {
      target: { value: "http.route" },
    });
    fireEvent.input(screen.getByLabelText("Extra dimensions 2: name or glob"), {
      target: { value: "env" },
    });
    fireEvent.input(screen.getByLabelText("Extra dimensions 2: default"), {
      target: { value: "prod" },
    });
    fireEvent.input(screen.getByLabelText("Extra dimensions 3: name or glob"), {
      target: { value: "k8s.*.name" },
    });
    expect(screen.getByLabelText<HTMLInputElement>("Extra dimensions 3: default").disabled).toBe(
      true,
    );
    fireEvent.click(screen.getByLabelText("Remove Extra dimensions 3"));
    expect(screen.queryByLabelText("Extra dimensions 3: name or glob")).toBeNull();
    fireEvent.input(screen.getByLabelText("Resource key attributes"), {
      target: { value: "service.name" },
    });
    fireEvent.click(screen.getByLabelText("status.code"));
    fireEvent.click(screen.getByText("Preview"));
    await screen.findByText("checkout");
    expect(screen.getByText("50.0%")).toBeTruthy();
    expect(screen.getByText("≤2: 1 · ≤4: 1")).toBeTruthy();
    expect(screen.getByText(/900 distinct values/)).toBeTruthy();
    expect(screen.getByText(/first 1 series/)).toBeTruthy();
    expect(screen.getByText(/spanmetrics: \{\}/)).toBeTruthy();
    const post = calls.find((c) => c.init?.method === "POST");
    const body = JSON.parse((post?.init?.body as string | undefined) ?? "{}") as {
      capture: string;
      settings: {
        namespace: string;
        dimensions: unknown[];
        exclude_dimensions: string[];
        histogram: { unit: string; buckets: number[] };
      };
    };
    expect(body.capture).toBe("c1");
    expect(body.settings.namespace).toBe("spans");
    expect(body.settings.dimensions).toEqual([
      { name: "http.route" },
      { name: "env", default: "prod" },
    ]);
    expect(body.settings.exclude_dimensions).toEqual(["status.code"]);
    expect(body.settings.histogram).toMatchObject({ type: "explicit", unit: "s", buckets: [2, 4] });
    // Turn the dimension on again.
    fireEvent.click(screen.getByLabelText("status.code"));
    expect(screen.getByLabelText<HTMLInputElement>("status.code").checked).toBe(true);
  });

  it("shows an error and an empty result", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          url.includes("/spanmetrics")
            ? new Response(JSON.stringify({ error: "histogram unit must be ms or s" }), {
                status: 400,
              })
            : new Response("x", { status: 500 }),
        ),
      ),
    );
    render(<SpanMetrics />);
    pick(screen.getByLabelText("Histogram"), "exponential");
    fireEvent.input(screen.getByLabelText("Max size"), { target: { value: "20" } });
    fireEvent.click(screen.getByText("Preview"));
    await screen.findByText(/must be ms or s/);
  });

  it("shows no series", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          new Response(
            JSON.stringify(
              url.includes("/spanmetrics")
                ? { ...result, series: [], warnings: undefined }
                : captures,
            ),
          ),
        ),
      ),
    );
    render(<SpanMetrics />);
    fireEvent.click(screen.getByText("Preview"));
    await screen.findByText(/No spans/);
  });
});

describe("helpers", () => {
  it("parses dimensions and settings", () => {
    expect(
      toDimensions([
        { key: "a", value: "" },
        { key: " b ", value: " x " },
        { key: " ", value: "y" },
      ]),
    ).toEqual([{ name: "a" }, { name: "b", default: "x" }]);
    const st = toSettings({
      ...EMPTY_FORM,
      namespace: " ",
      type: "exponential",
      unit: "ms",
      buckets: "1,2",
      maxSize: "40",
      dimensions: [],
      exclude: [],
      resourceKeys: "",
    });
    expect(st.namespace).toBeUndefined();
    expect(st.histogram).toMatchObject({ type: "exponential", unit: "ms", max_size: 40 });
    expect(toDimensions([{ key: "k8s.*.name", value: "x" }])).toEqual([{ glob: "k8s.*.name" }]);
    expect(isGlob("a.{b,c}") && !isGlob("a.b")).toBe(true);
    const more = toSettings({
      ...EMPTY_FORM,
      callsDimensions: [{ key: "m", value: "" }],
      histogramDimensions: [{ key: "d", value: "" }],
      histogramOff: true,
      selfTime: true,
      events: true,
      eventDimensions: [{ key: "exception.type", value: "" }],
      exemplars: true,
      exemplarsMax: "2",
    });
    expect(more.calls_dimensions).toEqual([{ name: "m" }]);
    expect(more.histogram).toMatchObject({
      disable: true,
      self_time: true,
      dimensions: [{ name: "d" }],
    });
    expect(more.events).toEqual({ enabled: true, dimensions: [{ name: "exception.type" }] });
    expect(more.exemplars).toEqual({ enabled: true, max_per_data_point: 2 });
    expect(more.aggregation_cardinality_limit).toBeUndefined();
    const opts = toSettings({
      ...EMPTY_FORM,
      scopes: "db, web",
      cardinalityLimit: "100",
      resourceAttrs: true,
      samplingMethod: true,
    });
    expect(opts).toMatchObject({
      include_instrumentation_scope: ["db", "web"],
      aggregation_cardinality_limit: 100,
      add_resource_attributes: true,
      enable_metrics_sampling_method: true,
    });
  });

  it("sends the connector options from the form", async () => {
    const calls: unknown[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        if (url.includes("/spanmetrics")) {
          calls.push(JSON.parse(init?.body as string));
        }
        return Promise.resolve(
          new Response(JSON.stringify(url.includes("/spanmetrics") ? result : captures)),
        );
      }),
    );
    render(<SpanMetrics />);
    fireEvent.input(screen.getByLabelText("Cardinality limit"), { target: { value: "5" } });
    fireEvent.click(screen.getByText("sampling.method"));
    fireEvent.click(screen.getByText("Preview"));
    await waitFor(() => {
      expect(calls).toHaveLength(1);
    });
    expect(calls[0]).toMatchObject({
      settings: { aggregation_cardinality_limit: 5, enable_metrics_sampling_method: true },
    });
  });

  it("shows the overflow series in one cell", () => {
    const over = { ...series, values: series.values.map(() => null), overflow: true };
    render(<Result res={{ ...result, series: [series, over] }} />);
    screen.getByText(/otel.metric.overflow=true/);
  });

  it("writes the buckets", () => {
    const s = series;
    expect(bucketText({ ...result, bounds: undefined }, { ...s, bucket_counts: [3] })).toBe(
      "+Inf: 3",
    );
    expect(
      bucketText(result, {
        ...s,
        exponential: { scale: 3, zero_count: 1, offset: 0, counts: [1, 2] },
      }),
    ).toBe("scale 3 · 2 buckets · zero 1");
    expect(
      bucketText(result, {
        ...s,
        bucket_counts: undefined,
        exponential: { scale: 3, zero_count: 0, offset: 0, counts: null },
      }),
    ).toBe("scale 3 · 0 buckets · zero 0");
    expect(bucketText(result, { ...s, bucket_counts: undefined })).toBe("");
  });
});

describe("Result", () => {
  it("shows the duration, self-time and events tables with exemplars", () => {
    const ex = {
      ...series,
      exemplars: [{ trace_id: "5b8efff798038103", span_id: "eee19b7ec3c1b174", value: 2 }],
    };
    const table = (metric: string) => ({
      metric,
      dimensions: result.dimensions,
      series_count: 1,
      time_series: 2,
      series: [ex],
    });
    render(
      <Result
        res={{
          ...result,
          duration: table("traces.span.metrics.duration"),
          self_time: table("traces.span.metrics.duration_self_time"),
          events: table("traces.span.metrics.events"),
        }}
      />,
    );
    expect(screen.getByText("traces.span.metrics.duration_self_time")).toBeTruthy();
    expect(screen.getByText("traces.span.metrics.events")).toBeTruthy();
    expect(screen.getByText("Events")).toBeTruthy();
    expect(screen.getAllByTitle("Open the trace").length).toBe(3);
  });

  it("shows the metric options", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(captures)))),
    );
    render(<SpanMetrics />);
    await screen.findAllByText(/^errors ·/);
    fireEvent.click(screen.getByLabelText("events"));
    fireEvent.click(screen.getByLabelText("exemplars"));
    fireEvent.click(screen.getByLabelText("Add dimension to Event dimensions"));
    fireEvent.input(screen.getByLabelText("Event dimensions 1: name or glob"), {
      target: { value: "exception.type" },
    });
    fireEvent.input(screen.getByLabelText("Exemplars per data point"), { target: { value: "3" } });
    fireEvent.click(screen.getByLabelText("Add dimension to Calls only"));
    fireEvent.input(screen.getByLabelText("Calls only 1: name or glob"), {
      target: { value: "a" },
    });
    fireEvent.click(screen.getByLabelText("Add dimension to Duration only"));
    fireEvent.input(screen.getByLabelText("Duration only 1: default"), { target: { value: "b" } });
    fireEvent.click(screen.getByLabelText("self time"));
    fireEvent.click(screen.getByLabelText("duration"));
    expect(screen.getByLabelText<HTMLInputElement>("duration").checked).toBe(false);
  });
});
