import { boxHeight, layoutKey, layoutMap, NODE_H, settle, tops } from "./mapLayout";
import type { MapGraph, MapNode } from "./pipemap";
import { ease, part } from "./tween";

const node = (id: string, rows = 0): MapNode => ({
  id,
  label: id,
  hint: "",
  items: 1,
  rate: 0,
  active: true,
  rows: Array.from({ length: rows }, (_, i) => ({
    kind: "filter",
    name: String(i),
    value: "",
    title: "",
  })),
});

const g: MapGraph = {
  services: [node("a"), node("b"), node("c")],
  senders: [node("p")],
  receivers: [node("r")],
  pipelines: [node("x", 6), node("y")],
  destinations: [node("d", 1), node("e")],
  edges: [],
  direct: [],
  piped: [],
};

describe("mapLayout", () => {
  it("centers one box and spreads more boxes over the height", () => {
    expect(tops([34], 122)).toEqual([44]);
    expect(tops([34, 34], 122)).toEqual([0, 88]);
    expect(tops([34, 34, 34], 122)).toEqual([0, 44, 88]);
    expect(tops([80, 34], 124)).toEqual([0, 90]);
    expect(tops([], 34)).toEqual([]);
  });

  it("opens room for the pipelines, and moves each box in small steps", () => {
    const shut = layoutMap(g, 0);
    const open = layoutMap(g, 1);
    expect([shut.width, open.width]).toEqual([1000, 1160]);
    expect(open.height).toBeGreaterThan(shut.height);
    const dst = (o: number) => layoutMap(g, o).columns[4]?.boxes[0];
    expect(dst(0)).toMatchObject({ x: 810, h: NODE_H });
    expect(dst(1)).toMatchObject({ x: 970, h: boxHeight(node("d", 1)) });
    let last = layoutMap(g, 0);
    for (let i = 1; i <= 50; i++) {
      const next = layoutMap(g, i / 50);
      next.columns.forEach((c, ci) => {
        c.boxes.forEach((b, bi) => {
          const was = last.columns[ci]?.boxes[bi];
          expect(Math.abs(b.x - (was?.x ?? 0))).toBeLessThan(5);
          expect(Math.abs(b.y - (was?.y ?? 0))).toBeLessThan(5);
        });
      });
      last = next;
    }
  });

  it("keeps the boxes of a column apart", () => {
    for (const c of layoutMap(g, 1).columns) {
      c.boxes.forEach((b, i) => {
        const next = c.boxes[i + 1];
        if (next) {
          expect(next.y).toBeGreaterThanOrEqual(b.y + b.h + 10);
        }
      });
    }
  });
});

describe("settle", () => {
  it("glides the boxes to their new places, and fades in the new ones", () => {
    const more = { ...g, senders: [node("q"), node("p")] };
    expect(layoutKey(more)).not.toBe(layoutKey(g));
    const [from, to] = [layoutMap(g, 1), layoutMap(more, 1)];
    const senders = (p: number) => settle(from, to, p).columns[1]?.boxes ?? [];
    expect(senders(0).map((b) => [b.n.id, b.y, b.fade])).toEqual([
      ["q", to.columns[1]?.boxes[0]?.y, 0],
      ["p", from.columns[1]?.boxes[0]?.y, 1],
    ]);
    expect(settle(from, to, 1)).toBe(to);
    expect(senders(0.5)[0]?.fade).toBe(0.5);
  });
});

describe("tween", () => {
  it("starts and stops slowly", () => {
    expect([ease(0), ease(0.5), ease(1)]).toEqual([0, 0.5, 1]);
    expect(ease(0.1)).toBeLessThan(0.1);
    expect(
      [part(0.1, 0.2, 0.6), part(0.4, 0.2, 0.6), part(1, 0.2, 0.6)].map((n) => +n.toFixed(2)),
    ).toEqual([0, 0.5, 1]);
  });
});
