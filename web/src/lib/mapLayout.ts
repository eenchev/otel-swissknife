// The places of the boxes of the Data flow map, in SVG units. The layout is
// a pure function of the graph and of open: 0 is the map without the
// pipelines, 1 the map with them, and between them the boxes are on their way.
import type { MapGraph, MapNode } from "./pipemap";

export const NODE_H = 34;
/** ROW_H is the height of a step in a box. */
export const ROW_H = 15;
const ROWS_PAD = 7;
const GAP = 10;
/** TOP is the room for the titles of the columns. */
const TOP = 24;

/** The columns: the title, and the left edge and width without and with the pipelines. */
const COLUMNS = [
  { key: "services", title: "Services", x: [0, 0], w: 190 },
  { key: "senders", title: "Senders", x: [270, 238], w: 190 },
  { key: "receivers", title: "Receivers", x: [540, 476], w: 190 },
  { key: "pipelines", title: "Pipelines", x: [660, 714], w: 208 },
  { key: "destinations", title: "Destinations", x: [810, 970], w: 190 },
] as const;

const WIDTH = [1000, 1160] as const;

export interface Box {
  n: MapNode;
  x: number;
  y: number;
  w: number;
  h: number;
  /** fade is below 1 while a new box comes in. */
  fade: number;
}

export interface Column {
  key: (typeof COLUMNS)[number]["key"];
  title: string;
  x: number;
  boxes: Box[];
}

export interface MapLayout {
  width: number;
  height: number;
  columns: Column[];
}

const between = (a: number, b: number, open: number): number => a + (b - a) * open;

/** boxHeight is the height of a box when all of its steps show. */
export function boxHeight(n: MapNode): number {
  const rows = n.rows?.length ?? 0;
  return NODE_H + (rows ? rows * ROW_H + ROWS_PAD : 0);
}

const stack = (hs: number[]): number =>
  hs.reduce((sum, h) => sum + h, 0) + GAP * Math.max(0, hs.length - 1);

/**
 * tops are the top edges of a column of boxes in a map of the height tall. One box
 * sits in the middle; more boxes spread evenly over the height, so the map
 * is symmetrical.
 */
export function tops(hs: number[], tall: number): number[] {
  const free = tall - hs.reduce((sum, h) => sum + h, 0);
  if (hs.length === 1) {
    return [free / 2];
  }
  let y = 0;
  return hs.map((h) => {
    const top = y;
    y += h + free / (hs.length - 1);
    return top;
  });
}

// place gives the top and the height of each box with (rows) or without steps.
function place(g: MapGraph, rows: boolean): { tall: number; at: Map<string, [number, number]> } {
  const cols = COLUMNS.filter((c) => rows || c.key !== "pipelines").map((c) => {
    const nodes = g[c.key];
    return { nodes, hs: nodes.map((n) => (rows ? boxHeight(n) : NODE_H)) };
  });
  const tall = Math.max(NODE_H, ...cols.map((c) => stack(c.hs)));
  const at = new Map<string, [number, number]>();
  for (const { nodes, hs } of cols) {
    const ys = tops(hs, tall);
    nodes.forEach((n, i) => at.set(n.id, [TOP + (ys[i] ?? 0), hs[i] ?? NODE_H]));
  }
  return { tall, at };
}

export function layoutMap(g: MapGraph, open: number): MapLayout {
  const shut = place(g, false);
  const wide = place(g, true);
  const tall = between(shut.tall, wide.tall, open);
  // The pipelines have no place in the closed map: they open at their own
  // height, in proportion to the height of the map.
  const scale = tall / wide.tall;
  const box = (n: MapNode, x: number, w: number): Box => {
    const b = wide.at.get(n.id) ?? [TOP, NODE_H];
    const a = shut.at.get(n.id);
    const h = a ? between(a[1], b[1], open) : b[1];
    const y = a ? between(a[0], b[0], open) : TOP + (b[0] - TOP) * scale;
    return { n, x, y, w, h, fade: 1 };
  };
  return {
    width: between(WIDTH[0], WIDTH[1], open),
    height: TOP + tall + GAP,
    columns: COLUMNS.map((c) => {
      const x = between(c.x[0], c.x[1], open);
      return { key: c.key, title: c.title, x, boxes: g[c.key].map((n) => box(n, x, c.w)) };
    }),
  };
}

/** layoutKey changes when boxes come, go or change places, or get other steps. */
export function layoutKey(g: MapGraph): string {
  return COLUMNS.map((c) =>
    g[c.key].map((n) => `${n.id}/${String(n.rows?.length ?? 0)}`).join(),
  ).join("|");
}

/**
 * settle is the layout on its way from an older one: p goes from 0 to 1. The
 * boxes that both have glide, and the new boxes fade in at their places.
 */
export function settle(from: MapLayout, to: MapLayout, p: number): MapLayout {
  if (p >= 1) {
    return to;
  }
  const old = new Map(from.columns.flatMap((c) => c.boxes).map((b) => [b.n.id, b]));
  const box = (b: Box): Box => {
    const a = old.get(b.n.id);
    return a
      ? {
          ...b,
          y: between(a.y, b.y, p),
          h: between(a.h, b.h, p),
          fade: between(a.fade, 1, p),
        }
      : { ...b, fade: p };
  };
  return {
    width: to.width,
    height: between(from.height, to.height, p),
    columns: to.columns.map((c) => ({ ...c, boxes: c.boxes.map(box) })),
  };
}
