// The places of the boxes of the cluster diagram (pages/clusterDiagram.tsx),
// in SVG units. Main is at the top, the shared storage in the middle, the
// ingestors at its left and the analyzers at its right. On a phone the two
// columns are below the storage, with room for the lines between them, so
// the text keeps its size.

export const BOX_H = 52;
/** storageHeight is the height of the storage box with some lines of text. */
const storageHeight = (lines: number): number => 32 + 13 * lines;
/** TITLE is the room above a group for its name. */
const TITLE = 20;
const GAP = 10;
/** DROP is the height of the lines between two levels. */
const DROP = 40;

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

/** The ids of the boxes of each group, from top to bottom. */
export interface ClusterGroups {
  main: string[];
  ingestor: string[];
  analyzer: string[];
}

export type Group = keyof ClusterGroups;

export interface ClusterLayout {
  width: number;
  height: number;
  storage: Rect;
  boxes: Map<string, Rect>;
  /** titles are the places of the names of the groups. */
  titles: Record<Group, [number, number]>;
}

export const STORAGE = "storage";

const WIDE = { width: 880, box: 205, storage: 240, mainRow: 4 } as const;
const PHONE = { width: 360, box: 160, storage: 260, mainRow: 2 } as const;

const stack = (n: number): number => n * BOX_H + Math.max(0, n - 1) * GAP;

/** layoutCluster gives each box its place. lines is the text below the title of the storage. */
export function layoutCluster(g: ClusterGroups, narrow: boolean, lines = 2): ClusterLayout {
  const storageH = storageHeight(lines);
  const { width, box, storage: storageW, mainRow } = narrow ? PHONE : WIDE;
  const right = width - box;
  const boxes = new Map<string, Rect>();

  // Main: rows of boxes in the middle. On a phone two boxes stand at the
  // edges, over the two columns below.
  const cols = Math.min(mainRow, Math.max(1, g.main.length));
  const step = narrow ? right : box + 20;
  const left = (width - (cols - 1) * step - box) / 2;
  g.main.forEach((id, i) => {
    const y = TITLE + Math.floor(i / cols) * (BOX_H + GAP);
    boxes.set(id, { x: left + (i % cols) * step, y, w: box, h: BOX_H });
  });
  const mainEnd = TITLE + stack(Math.ceil(g.main.length / cols));

  const tall = Math.max(stack(g.ingestor.length), stack(g.analyzer.length));
  const storage: Rect = {
    x: (width - storageW) / 2,
    y: mainEnd + DROP,
    w: storageW,
    h: storageH,
  };
  let top = mainEnd + DROP;
  let height: number;
  if (narrow) {
    top += storageH + DROP;
    height = top + tall;
  } else {
    // The storage and both columns have their middles on one line.
    const body = Math.max(tall, storageH);
    storage.y += (body - storageH) / 2;
    height = top + body;
  }
  const column = (ids: string[], x: number): [number, number] => {
    const free = height - top - stack(ids.length);
    const y0 = top + (narrow ? 0 : free / 2);
    ids.forEach((id, i) => {
      boxes.set(id, { x, y: y0 + i * (BOX_H + GAP), w: box, h: BOX_H });
    });
    return [x, y0 - 7];
  };
  return {
    width,
    height: height + 2, // the stroke of the last box
    storage,
    boxes,
    titles: {
      main: [left, TITLE - 7],
      ingestor: column(g.ingestor, 0),
      analyzer: column(g.analyzer, right),
    },
  };
}

/** layoutKey changes when a box comes, goes or gets another place. */
export function layoutKey(l: ClusterLayout): string {
  const place = (r: Rect): string => [r.x, r.y, r.h].join();
  return [l.width, l.height, place(l.storage), ...[...l.boxes].map(([k, r]) => k + place(r))].join(
    "|",
  );
}

/** glide is the layout on its way from an older one: p goes from 0 to 1. A new box starts at its place. */
export function glide(from: ClusterLayout, to: ClusterLayout, p: number): ClusterLayout {
  if (p >= 1) {
    return to;
  }
  const mix = (a: number, b: number): number => a + (b - a) * p;
  const rect = (a: Rect | undefined, b: Rect): Rect =>
    a ? { ...b, x: mix(a.x, b.x), y: mix(a.y, b.y), h: mix(a.h, b.h) } : b;
  const title = (g: Group): [number, number] => [
    mix(from.titles[g][0], to.titles[g][0]),
    mix(from.titles[g][1], to.titles[g][1]),
  ];
  return {
    width: to.width,
    height: mix(from.height, to.height),
    storage: rect(from.storage, to.storage),
    boxes: new Map([...to.boxes].map(([id, b]) => [id, rect(from.boxes.get(id), b)])),
    titles: { main: title("main"), ingestor: title("ingestor"), analyzer: title("analyzer") },
  };
}

const at = (...n: number[]): string => n.map((v) => String(Math.round(v * 10) / 10)).join(",");

/** TRUNK is how far a line of the phone layout runs from the middle. */
const TRUNK = 8;

// elbow leaves the storage down (or up, to Main), and turns to the side of
// the box: a curve would run behind the boxes between them.
function elbow(s: Rect, b: Rect, group: Group): string {
  const mid = s.x + s.w / 2;
  const up = b.y < s.y;
  const y1 = up ? s.y : s.y + s.h;
  const y2 = b.y + b.h / 2;
  const isLeft = b.x + b.w / 2 < mid;
  const shift = group === "main" ? 0 : isLeft ? -TRUNK : TRUNK;
  const x1 = mid + shift;
  const x2 = isLeft ? b.x + b.w : b.x;
  const r = Math.min(8, Math.abs(x2 - x1), Math.abs(y2 - y1));
  const turn = y2 + (up ? r : -r);
  const side = x2 < x1 ? -r : r;
  return `M${at(x1, y1)} V${at(turn)} Q${at(x1, y2)} ${at(x1 + side, y2)} H${at(x2)}`;
}

/** linePath is the line from the storage to a box. */
export function linePath(s: Rect, b: Rect, group: Group, narrow: boolean): string {
  const sx = s.x + s.w / 2;
  const bx = b.x + b.w / 2;
  if (group === "main" && (!narrow || Math.abs(sx - bx) < b.w / 2)) {
    const [y1, y2] = [s.y, b.y + b.h];
    const mid = (y1 + y2) / 2;
    return `M${at(sx, y1)} C${at(sx, mid)} ${at(bx, mid)} ${at(bx, y2)}`;
  }
  if (narrow) {
    return elbow(s, b, group);
  }
  const toLeft = bx < sx;
  const x1 = toLeft ? s.x : s.x + s.w;
  const x2 = toLeft ? b.x + b.w : b.x;
  const [y1, y2] = [s.y + s.h / 2, b.y + b.h / 2];
  const mid = (x1 + x2) / 2;
  return `M${at(x1, y1)} C${at(mid, y1)} ${at(mid, y2)} ${at(x2, y2)}`;
}
