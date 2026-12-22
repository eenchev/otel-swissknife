import { cleanRules, cleanSampling, describeFilter, describeSampling, needsValue } from "./filters";

describe("filters", () => {
  it("describes rules", () => {
    expect(describeFilter({ match: [] })).toBe("everything");
    expect(
      describeFilter({
        match: [
          { field: "error", op: "eq", value: "true" },
          { field: "attributes.user", op: "exists" },
        ],
        any: [
          { field: "service", op: "in", values: ["a", "b"] },
          { field: "name", op: "contains", value: "GET" },
        ],
      }),
    ).toBe(
      "error is true AND attributes.user exists AND (service is one of a,b OR name contains GET)",
    );
  });

  it("describes sampling", () => {
    expect(describeSampling(undefined)).toBe("");
    expect(describeSampling({ mode: "trace", percent: 5, per_second: 10 })).toBe(
      " · sampling: 5% of traces, ≤10/s",
    );
    expect(describeSampling({ max_per_key: 3, key: "name" })).toBe(
      " · sampling: ≤3 per name per 1m",
    );
  });

  it("cleans the sampling form", () => {
    expect(cleanSampling({})).toBeUndefined();
    expect(cleanSampling({ per_second: "", burst: "5" })).toBeUndefined();
    expect(
      cleanSampling({ mode: "percent", percent: "12.5", per_second: "100", burst: "0" }),
    ).toEqual({ mode: "percent", percent: 12.5, per_second: 100 });
    expect(cleanSampling({ key: "name", max_per_key: "2", window: "30s" })).toEqual({
      key: "name",
      max_per_key: 2,
      window: "30s",
    });
    expect(cleanSampling({ max_per_key: "2" })).toBeUndefined();
  });

  it("drops empty rules", () => {
    expect(
      cleanRules([
        { field: "", op: "eq" },
        { field: "name", op: "exists" },
      ]),
    ).toEqual([{ field: "name", op: "exists", value: "" }]);
  });

  it("keeps the list of an in rule", () => {
    const values = ["a,1", "b"];
    expect(cleanRules([{ field: "name", op: "in", values }])).toEqual([
      { field: "name", op: "in", values },
    ]);
    expect(cleanRules([{ field: "name", op: "regex", values: ["a"] }])).toEqual([
      { field: "name", op: "regex", value: "a" },
    ]);
  });
});

test("json, exists and not_exists take no value", () => {
  expect(needsValue("json")).toBe(false);
  expect(needsValue("exists")).toBe(false);
  expect(needsValue("eq")).toBe(true);
  expect(describeFilter({ match: [{ field: "body", op: "json" }] })).toBe("body is JSON");
});
