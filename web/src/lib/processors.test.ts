import { describe, expect, it } from "vitest";

import { changed, clean, lines, move, newStep, toConfig } from "./processors";

describe("processors", () => {
  it("splits lines", () => {
    expect(lines(" a \n\n b\n")).toEqual(["a", "b"]);
  });
  it("cleans steps", () => {
    const c = clean([{ name: "a", type: "filter", signal: "logs", conditions: ["x ", "", "y"] }]);
    expect(c[0]?.conditions).toEqual(["x", "y"]);
    expect(c[0]?.statements).toBeUndefined();
  });
  it("moves steps", () => {
    expect(move([1, 2, 3], 0, 1)).toEqual([2, 1, 3]);
    expect(move([1, 2, 3], 0, -1)).toEqual([1, 2, 3]);
  });
  it("names new steps", () => {
    const s = newStep([{ name: "filter-2", type: "filter", signal: "logs" }], "filter", "logs");
    expect(s.name).toBe("filter-3");
    expect(s.conditions).toEqual([]);
    expect(newStep([], "transform", "traces").statements).toEqual([]);
  });
  it("finds changes", () => {
    const before = { resource: { a: 1 }, scope: {}, item: { name: "x", attributes: { k: 1 } } };
    const after = { resource: { a: 2 }, scope: {}, item: { name: "x", attributes: { k: 2 } } };
    expect(changed({ seq: 1, before, after, dropped: false })).toEqual([
      "resource.a",
      "attributes",
    ]);
    expect(changed({ seq: 1, before, dropped: true })).toEqual([]);
  });
  it("strips counters", () => {
    const c = toConfig({
      name: "a",
      type: "filter",
      signal: "logs",
      items: 3,
      dropped: 1,
      errors: 0,
    });
    expect(c).toEqual({ name: "a", type: "filter", signal: "logs" });
  });
});
