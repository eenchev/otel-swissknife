import { fireEvent, render, screen } from "@testing-library/preact";

import type { SpanMetricsResult, SpanMetricsSeries } from "../lib/spanMetricsTypes";
import { bucketText, parseDimensions, SpanMetrics, toSettings } from "./spanMetrics";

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
    await screen.findByText("errors");
    fireEvent.change(screen.getByLabelText("Capture Spans"), { target: { value: "c1" } });
    fireEvent.input(screen.getByLabelText("Namespace"), { target: { value: "spans" } });
    fireEvent.input(screen.getByLabelText("Buckets"), { target: { value: "2, 4" } });
    fireEvent.change(screen.getByLabelText("Unit"), { target: { value: "s" } });
    fireEvent.input(screen.getByLabelText("Extra dimensions"), {
      target: { value: "http.route\nenv=prod" },
    });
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
        exclude_dimensions: string[];
        histogram: { unit: string; buckets: number[] };
      };
    };
    expect(body.capture).toBe("c1");
    expect(body.settings.namespace).toBe("spans");
    expect(body.settings.exclude_dimensions).toEqual(["status.code"]);
    expect(body.settings.histogram).toEqual({ type: "explicit", unit: "s", buckets: [2, 4] });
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
    fireEvent.change(screen.getByLabelText("Histogram"), { target: { value: "exponential" } });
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
    expect(parseDimensions("a\n b = x \n\n")).toEqual([{ name: "a" }, { name: "b", default: "x" }]);
    const st = toSettings({
      namespace: " ",
      type: "exponential",
      unit: "ms",
      buckets: "1,2",
      maxSize: "40",
      dimensions: "",
      exclude: [],
      resourceKeys: "",
    });
    expect(st.namespace).toBeUndefined();
    expect(st.histogram).toEqual({ type: "exponential", unit: "ms", max_size: 40 });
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
