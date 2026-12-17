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
});
