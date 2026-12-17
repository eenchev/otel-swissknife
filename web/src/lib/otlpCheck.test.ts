import { otlpCheck } from "./otlpCheck";

describe("otlpCheck", () => {
  it("counts the items", () => {
    const t =
      '{"resourceSpans":[{"scopeSpans":[{"spans":[{"name":"a","x":{{seq}}},{"name":"b"}]}]}]}';
    expect(otlpCheck("traces", t)).toEqual({ ok: true, text: "1 resource, 2 spans" });
    const l = '{"resourceLogs":[{"scopeLogs":[{"logRecords":[{}]}]},{"scopeLogs":[]}]}';
    expect(otlpCheck("logs", l)).toEqual({ ok: true, text: "2 resources, 1 log records" });
  });

  it("tells what is wrong", () => {
    expect(otlpCheck("traces", "{").ok).toBe(false);
    expect(otlpCheck("traces", "{").text).toMatch(/^Not valid JSON/);
    expect(otlpCheck("metrics", '{"resourceSpans":[]}').text).toMatch(/No resourceMetrics/);
    expect(otlpCheck("metrics", '{"resourceMetrics":[{}]}')).toEqual({
      ok: false,
      text: "1 resource, 0 metrics",
    });
  });
});
