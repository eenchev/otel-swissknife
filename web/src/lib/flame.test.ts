import {
  buildTree,
  colorOf,
  type Frame,
  functions,
  layout,
  nodeAt,
  packageOf,
  sandwich,
  SEP,
} from "./flame";

// main calls handle (which calls parse) and write; parse calls handle
// again (recursion).
const FRAMES: Frame[] = [
  { name: "total", depth: 0, self: 0, total: 10 },
  { name: "main", depth: 1, self: 0, total: 10 },
  { name: "handle", depth: 2, self: 1, total: 4 },
  { name: "parse", depth: 3, self: 1, total: 3 },
  { name: "handle", depth: 4, self: 2, total: 2 },
  { name: "write", depth: 2, self: 6, total: 6 },
];

describe("flame graph", () => {
  it("builds the tree of the depth-first frames", () => {
    const root = buildTree(FRAMES);
    expect(root.total).toBe(10);
    const main = root.children[0];
    expect(main?.name).toBe("main");
    expect(main?.children.map((c) => c.name)).toEqual(["handle", "write"]);
    expect(main?.children[0]?.children[0]?.children[0]?.self).toBe(2);
    expect(buildTree([]).total).toBe(0);
  });

  it("lays out the bars and zooms on a frame", () => {
    const root = buildTree(FRAMES);
    const bars = layout(root);
    expect(bars.length).toBe(6);
    const write = bars.find((b) => b.node.name === "write");
    expect(write).toMatchObject({
      key: ["total", "main", "write"].join(SEP),
      depth: 2,
      x: 0.4,
      w: 0.6,
    });
    // Zoomed on handle: the ancestors take the full width, handle too.
    const zoomed = layout(root, ["total", "main", "handle"].join(SEP));
    expect(zoomed.filter((b) => b.w === 1).map((b) => b.node.name)).toEqual([
      "total",
      "main",
      "handle",
    ]);
    expect(zoomed.find((b) => b.node.name === "parse")?.w).toBe(0.75);
    expect(zoomed.some((b) => b.node.name === "write")).toBe(false);
    // An unknown key stops at the last known frame.
    expect(nodeAt(root, ["total", "main", "nope"].join(SEP)).length).toBe(2);
  });

  it("zooms on a function with a ; in its name", () => {
    const root = buildTree([
      { name: "total", depth: 0, self: 0, total: 2 },
      { name: "f<a;b>", depth: 1, self: 1, total: 2 },
      { name: "g", depth: 2, self: 1, total: 1 },
    ]);
    const zoomed = layout(root, ["total", "f<a;b>"].join(SEP));
    expect(zoomed.find((b) => b.node.name === "g")?.w).toBe(0.5);
  });

  it("makes the sandwich of a function", () => {
    const s = sandwich(buildTree(FRAMES), "handle");
    // The outer handle counts once with its recursive call.
    expect(s.callees.total).toBe(4);
    expect(s.callees.children[0]?.name).toBe("parse");
    expect(s.callers.total).toBe(4);
    expect(s.callers.children[0]).toMatchObject({ name: "main", total: 4, self: 4 });
    const top = sandwich(buildTree(FRAMES), "main");
    expect(top.callers).toMatchObject({ total: 10, self: 10, children: [] });
  });

  it("adds up the functions", () => {
    const rows = functions(buildTree(FRAMES));
    expect(rows[0]).toEqual({ name: "write", self: 6, total: 6 });
    expect(rows.find((r) => r.name === "handle")).toEqual({ name: "handle", self: 3, total: 4 });
    expect(rows.find((r) => r.name === "main")).toEqual({ name: "main", self: 0, total: 10 });
  });

  it("colors the functions of a package the same", () => {
    expect(packageOf("database/sql.(*DB).Query")).toBe("database/sql");
    expect(packageOf("runtime.mallocgc")).toBe("runtime");
    expect(packageOf("main")).toBe("main");
    expect(colorOf("runtime.mallocgc")).toBe(colorOf("runtime.gcStart"));
    expect(colorOf("x")).toMatch(/^hsl\(/);
  });
});
