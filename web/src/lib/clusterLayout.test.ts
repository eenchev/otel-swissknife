import {
  type ClusterGroups,
  glide,
  layoutCluster,
  layoutKey,
  linePath,
  type Rect,
} from "./clusterLayout";

const ids = (p: string, n: number): string[] => Array.from({ length: n }, (_, i) => p + String(i));

const setups: [string, ClusterGroups][] = [
  ["one of each", { main: ["m"], ingestor: ["i"], analyzer: ["a"] }],
  ["two mains", { main: ids("m", 2), ingestor: ids("i", 3), analyzer: ids("a", 2) }],
  ["the most", { main: ids("m", 5), ingestor: ids("i", 11), analyzer: ids("a", 4) }],
];

const overlap = (a: Rect, b: Rect): boolean =>
  a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

describe("layoutCluster", () => {
  for (const [name, g] of setups) {
    for (const narrow of [false, true]) {
      it(`keeps the boxes apart and in the diagram: ${name}, ${narrow ? "phone" : "desktop"}`, () => {
        const l = layoutCluster(g, narrow);
        const all = [l.storage, ...l.boxes.values()];
        expect(all).toHaveLength(1 + g.main.length + g.ingestor.length + g.analyzer.length);
        all.forEach((a, i) => {
          expect(a.x).toBeGreaterThanOrEqual(0);
          expect(a.y).toBeGreaterThanOrEqual(0);
          expect(a.x + a.w).toBeLessThanOrEqual(l.width);
          expect(a.y + a.h).toBeLessThanOrEqual(l.height);
          expect(all.slice(i + 1).some((b) => overlap(a, b))).toBe(false);
        });
      });
    }
  }

  it("puts the columns beside the storage, and below it on a phone", () => {
    const g: ClusterGroups = { main: ["m"], ingestor: ["i"], analyzer: ["a"] };
    const wide = layoutCluster(g, false);
    expect(wide.boxes.get("i")?.x).toBeLessThan(wide.storage.x);
    expect(wide.boxes.get("a")?.x).toBeGreaterThan(wide.storage.x);
    const phone = layoutCluster(g, true);
    expect(phone.boxes.get("i")?.y).toBeGreaterThan(phone.storage.y + phone.storage.h);
  });

  it("glides the boxes to their new places", () => {
    const one = layoutCluster({ main: ["m"], ingestor: ["i"], analyzer: ["a"] }, false);
    const two = layoutCluster({ main: ["m"], ingestor: ["h", "i"], analyzer: ["a"] }, false);
    expect(layoutKey(one)).not.toBe(layoutKey(two));
    const half = glide(one, two, 0.5);
    const y = (l: typeof one, id: string): number => l.boxes.get(id)?.y ?? NaN;
    expect(y(half, "i")).toBe((y(one, "i") + y(two, "i")) / 2);
    expect(y(half, "h")).toBe(y(two, "h"));
    expect(glide(one, two, 1)).toBe(two);
  });

  it("ends each line at the edge of its box", () => {
    const s: Rect = { x: 100, y: 100, w: 160, h: 58 };
    const left: Rect = { x: 0, y: 200, w: 160, h: 52 };
    const right: Rect = { ...left, x: 200 };
    expect(linePath(s, left, "ingestor", true)).toMatch(/^M172,158 .* H160$/);
    expect(linePath(s, right, "analyzer", true)).toMatch(/^M188,158 .* H200$/);
    expect(linePath(s, { ...left, y: 0 }, "main", true)).toMatch(/^M180,100 .* H160$/);
    expect(linePath(s, { ...left, x: 100, y: 0 }, "main", false)).toMatch(/ 180,52$/);
  });
});
