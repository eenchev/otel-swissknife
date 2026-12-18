import { describe, expect, it } from "vitest";

import { itemFields } from "./itemFields";

describe("itemFields", () => {
  it("orders and formats span fields", () => {
    const f = itemFields({
      trace_id: "ab",
      dropped_attributes_count: 0,
      trace_state: "",
      duration_ms: 1234.5,
      status: { code: "ERROR", message: "boom" },
      name: "GET /",
      zzz: 1,
    });
    expect(f).toEqual([
      { key: "name", text: "GET /" },
      { key: "status", text: "ERROR: boom", bad: true },
      { key: "duration", text: "1,234.5 ms" },
      { key: "trace_id", text: "ab" },
      { key: "zzz", text: "1" },
    ]);
  });

  it("keeps a counter that is not zero", () => {
    const f = itemFields({
      dropped_attributes_count: 2,
      status: { code: "OK", message: "" },
      positive: {},
    });
    expect(f).toEqual([
      { key: "status", text: "OK", bad: false },
      { key: "dropped_attributes_count", text: "2" },
    ]);
  });

  it("shows profile value types in short and hides the top functions", () => {
    const f = itemFields({
      profile_id: "ab",
      samples: 7,
      sample_type: { type: "cpu", unit: "nanoseconds" },
      period_type: { type: "", unit: "" },
      period: 0,
      original_payload_bytes: 0,
      top_functions: [{ function: "main", self: 1 }],
    });
    expect(f).toEqual([
      { key: "sample_type", text: "cpu/nanoseconds" },
      { key: "samples", text: "7" },
      { key: "profile_id", text: "ab" },
    ]);
  });
});
