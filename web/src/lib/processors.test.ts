import { describe, expect, it } from "vitest";

import {
  EXAMPLES,
  type PreviewItem,
  attrChanges,
  changed,
  clean,
  lines,
  move,
  newStep,
  summary,
  toConfig,
} from "./processors";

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
  it("lists attribute changes and counts results", () => {
    const it0: PreviewItem = {
      seq: 1,
      before: {
        resource: { attributes: { a: 1 } },
        scope: {},
        item: { attributes: { k: "v", gone: 1 } },
      },
      after: {
        resource: { attributes: { a: 2 } },
        scope: {},
        item: { attributes: { k: "v", env: "prod" } },
      },
      dropped: false,
    };
    expect(attrChanges(it0)).toEqual([
      { key: "resource.a", before: 1, after: 2 },
      { key: "gone", before: 1, after: undefined },
      { key: "env", before: undefined, after: "prod" },
    ]);
    expect(attrChanges({ ...it0, after: undefined })).toEqual([]);
    const same: PreviewItem = { ...it0, after: it0.before };
    expect(
      summary([it0, same, { ...it0, dropped: true, after: undefined }, { ...it0, error: "x" }]),
    ).toEqual({ changed: 1, dropped: 1, unchanged: 1, errors: 1 });
    expect(EXAMPLES.filter.length).toBeGreaterThan(0);
  });
});
