// The flame graph of profiles: the tree of the frames from the API, its
// layout, the sandwich of one function, the function table and the color
// of a frame.

// Frame is one frame of GET /profiles/flame, in depth-first order.
export interface Frame {
  name: string;
  depth: number;
  self: number;
  total: number;
}

export interface ProfileFlame {
  capture: string;
  sample_type: string;
  sample_types: string[];
  profiles: number;
  frames: Frame[];
}

export interface FlameNode {
  name: string;
  self: number;
  total: number;
  children: FlameNode[];
}

// buildTree makes the tree of the depth-first frames. The parent of a
// frame is the last frame before it with a smaller depth.
export function buildTree(frames: Frame[]): FlameNode {
  const root: FlameNode = { name: "total", self: 0, total: 0, children: [] };
  const path: FlameNode[] = [];
  for (const f of frames) {
    const n: FlameNode = { name: f.name, self: f.self, total: f.total, children: [] };
    if (f.depth === 0) {
      Object.assign(root, { name: f.name, self: f.self, total: f.total });
      path.length = 0;
      path.push(root);
      continue;
    }
    path.length = Math.min(path.length, f.depth);
    path[path.length - 1]?.children.push(n);
    path.push(n);
  }
  return root;
}

// Bar is one frame on the screen: x and w are parts of the width (0 to 1).
export interface Bar {
  node: FlameNode;
  key: string;
  depth: number;
  x: number;
  w: number;
}

// SEP joins the names of a key. Function names do not have it (";" can be
// in a name, for example in C++ templates).
export const SEP = "\u001f";

// MIN_WIDTH is the smallest bar to draw, as a part of the width.
const MIN_WIDTH = 0.002;

// nodeAt finds the path to the node of a key (the names from the root,
// joined by SEP).
export function nodeAt(root: FlameNode, key: string): FlameNode[] {
  const path = [root];
  for (const name of key === "" ? [] : key.split(SEP).slice(1)) {
    const next = path[path.length - 1]?.children.find((c) => c.name === name);
    if (!next) {
      break;
    }
    path.push(next);
  }
  return path;
}

// layout gives the bars of the graph, zoomed on the node of focus: its
// ancestors take the full width above it.
export function layout(root: FlameNode, focus = ""): Bar[] {
  const path = nodeAt(root, focus);
  const out: Bar[] = [];
  let key = "";
  path.forEach((n, depth) => {
    key = depth === 0 ? n.name : key + SEP + n.name;
    out.push({ node: n, key, depth, x: 0, w: 1 });
  });
  const top = path[path.length - 1] ?? root;
  const add = (n: FlameNode, k: string, depth: number, x: number): void => {
    let cx = x;
    for (const c of n.children) {
      const w = top.total > 0 ? c.total / top.total : 0;
      if (w >= MIN_WIDTH) {
        const ck = k + SEP + c.name;
        out.push({ node: c, key: ck, depth, x: cx, w });
        add(c, ck, depth + 1, cx);
      }
      cx += w;
    }
  };
  add(top, key, path.length, 0);
  return out;
}

// merge adds the tree of b into a.
function merge(a: FlameNode, b: FlameNode): void {
  a.self += b.self;
  a.total += b.total;
  for (const c of b.children) {
    let m = a.children.find((x) => x.name === c.name);
    if (!m) {
      m = { name: c.name, self: 0, total: 0, children: [] };
      a.children.push(m);
    }
    merge(m, c);
  }
}

// Sandwich is the view of one function: its callers (the tree of the
// paths from the function up to the root) and its callees (all calls
// from the function, merged).
export interface Sandwich {
  callers: FlameNode;
  callees: FlameNode;
}

// sandwich finds the frames of fn. A frame of fn inside another frame of
// fn (recursion) counts once, with its outer frame.
export function sandwich(root: FlameNode, fn: string): Sandwich {
  const callers: FlameNode = { name: fn, self: 0, total: 0, children: [] };
  const callees: FlameNode = { name: fn, self: 0, total: 0, children: [] };
  const walk = (n: FlameNode, up: FlameNode[]): void => {
    if (n.name === fn && n !== root) {
      merge(callees, n);
      // The callers tree goes from fn up to the root.
      let c = callers;
      c.total += n.total;
      for (let i = up.length - 1; i >= 1; i--) {
        const name = up[i]?.name ?? "";
        let next = c.children.find((x) => x.name === name);
        if (!next) {
          next = { name, self: 0, total: 0, children: [] };
          c.children.push(next);
        }
        next.total += n.total;
        c = next;
      }
      // The outermost caller ends the path.
      c.self += n.total;
      return;
    }
    up.push(n);
    for (const ch of n.children) {
      walk(ch, up);
    }
    up.pop();
  };
  walk(root, []);
  return { callers, callees };
}

// FunctionRow is one function of the table: self is the value where it is
// the leaf frame, total where it is anywhere in the stack.
export interface FunctionRow {
  name: string;
  self: number;
  total: number;
}

// functions adds up the frames by function, highest self value first.
export function functions(root: FlameNode): FunctionRow[] {
  const rows = new Map<string, FunctionRow>();
  // inStack counts the frames of each function on the current path.
  const inStack = new Map<string, number>();
  const walk = (n: FlameNode): void => {
    let row = rows.get(n.name);
    if (!row) {
      row = { name: n.name, self: 0, total: 0 };
      rows.set(n.name, row);
    }
    row.self += n.self;
    const depth = inStack.get(n.name) ?? 0;
    // A recursive function counts once per stack.
    if (depth === 0) {
      row.total += n.total;
    }
    inStack.set(n.name, depth + 1);
    for (const c of n.children) {
      walk(c);
    }
    inStack.set(n.name, depth);
  };
  for (const c of root.children) {
    walk(c);
  }
  return [...rows.values()].sort(
    (a, b) => b.self - a.self || b.total - a.total || a.name.localeCompare(b.name),
  );
}

// packageOf is the package of a function: the part before the first "."
// after the last "/", for example database/sql of database/sql.(*DB).Query.
export function packageOf(name: string): string {
  const slash = name.lastIndexOf("/");
  const dot = name.indexOf(".", slash + 1);
  return dot > 0 ? name.slice(0, dot) : name;
}

// colorOf gives the same warm color to all functions of a package.
export function colorOf(name: string): string {
  let h = 0;
  for (const ch of packageOf(name)) {
    h = (h * 31 + (ch.codePointAt(0) ?? 0)) % 997;
  }
  // Hues from red (0) to yellow (60), as in most flame graphs.
  return `hsl(${String(h % 60)} 70% ${String(58 + (h % 3) * 6)}%)`;
}
