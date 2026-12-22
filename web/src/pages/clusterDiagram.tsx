// The diagram of the processes of a distributed setup (docs/cluster.md#ui):
// Main, the ingestors and the analyzers, each with a line to the shared
// storage, because no process calls another one.
import type { JSX } from "preact";

import { Help } from "../components/popover";
import { scrollRegion } from "../components/ui";
import { stageStyle, useViewport, ZoomBar } from "../components/zoom";
import {
  type ClusterLayout,
  type Group,
  layoutCluster,
  linePath,
  type Rect,
  STORAGE,
} from "../lib/clusterLayout";
import { type ClusterNode, groupNodes, shorten, type Tone } from "../lib/clusterNodes";
import type { ClusterSummary, Instance } from "../lib/clusterTypes";
import { fmtNum } from "../lib/format";
import { useNarrow } from "../lib/hooks";
import { type Drag, keepIn, useBlockScroll, useDrag } from "./mapDrag";

const TITLES: [Group, string][] = [
  ["main", "Main"],
  ["ingestor", "Ingestors"],
  ["analyzer", "Analyzers"],
];

const COLOR: Record<Tone, string> = {
  ok: "var(--accent)",
  warn: "var(--warn)",
  bad: "var(--bad)",
  none: "var(--border)",
};

interface BoxProps {
  r: Rect;
  title: string;
  lines: { text: string; color?: string | undefined }[];
  tip: string;
  stroke: string;
  strong?: boolean;
  dashed?: boolean;
  selected?: boolean | undefined;
  onClick: () => void;
  onGrab: (e: PointerEvent) => void;
}

function Box(props: BoxProps): JSX.Element {
  const { r, selected } = props;
  const max = Math.floor((r.w - 18) / 6.6);
  return (
    <g
      class="map-node clickable"
      role="button"
      tabIndex={0}
      aria-pressed={selected}
      onClick={props.onClick}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          props.onClick();
        }
      }}
      onPointerDown={props.onGrab}
    >
      <title>{props.tip}</title>
      <rect
        x={r.x + 1}
        y={r.y + 1}
        width={r.w - 2}
        height={r.h - 2}
        rx={6}
        fill={selected || props.strong ? "var(--surface-2)" : "var(--surface-1)"}
        stroke={selected ? "var(--text-primary)" : props.stroke}
        stroke-width={props.strong ? 2 : 1.5}
        stroke-dasharray={props.dashed ? "4 3" : undefined}
      />
      <text x={r.x + 10} y={r.y + 17} font-size="12" fill="var(--text-primary)">
        {shorten(props.title, max)}
      </text>
      {props.lines.map((l, i) => (
        <text
          key={i}
          x={r.x + 10}
          y={r.y + 31 + i * 13}
          font-size="10"
          fill={l.color ?? "var(--text-secondary)"}
        >
          {l.text}
        </text>
      ))}
    </g>
  );
}

// Note is the text in the place of a box: no process, or more processes.
function Note({ n, r }: { n: ClusterNode; r: Rect }): JSX.Element {
  const none = n.kind === "none";
  return (
    <a href="#/cluster?tab=instances">
      <rect
        x={r.x + 1}
        y={r.y + 1}
        width={r.w - 2}
        height={r.h - 2}
        rx={6}
        fill="transparent"
        stroke={none ? "var(--border)" : "none"}
        stroke-dasharray="4 3"
      />
      <text
        x={r.x + r.w / 2}
        y={r.y + r.h / 2 + 4}
        font-size="11"
        text-anchor="middle"
        fill={none ? "var(--text-muted)" : "var(--accent)"}
      >
        {n.title}
      </text>
    </a>
  );
}

// isLate tells a process with no heartbeat for some time.
const isLate = (n: ClusterNode): boolean =>
  n.kind === "instance" && (n.tone === "bad" || n.status.startsWith("stale"));

// lineOrder puts the live lines on top: on a phone the lines share a part,
// and a late process must not colour the part of the others.
const lineOrder = (n: ClusterNode): number => (isLate(n) ? 0 : n.idle ? 1 : 2);

// faint is a quiet color that covers the lines under it.
const faint = (color: string): string => `color-mix(in srgb, ${color} 55%, var(--surface-1))`;

// Line joins a box to the storage. The dots run as the data does: from an
// ingestor to the storage, and from the storage to the others. A standby
// Main has no dots, and a process with a late heartbeat a dashed line.
function Line(props: { n: ClusterNode; d: string; dim: boolean }): JSX.Element {
  const { n, d } = props;
  const late = isLate(n);
  const opacity = props.dim ? 0.15 : 1;
  const color = late ? COLOR[n.tone] : faint(n.idle ? "var(--text-muted)" : COLOR.ok);
  return (
    <>
      <path
        d={d}
        fill="none"
        style={{ stroke: color }}
        stroke-opacity={opacity}
        stroke-width="1.5"
        stroke-dasharray={late ? "5 4" : undefined}
      />
      {!late && !n.idle && (
        <path
          d={d}
          class={n.group === "ingestor" ? "map-flow back" : "map-flow"}
          fill="none"
          stroke-opacity={opacity}
        />
      )}
    </>
  );
}

function storageLines(s: ClusterSummary | null): { text: string; color?: string | undefined }[] {
  if (!s) {
    return [];
  }
  const free = s.leased_partitions < s.partitions;
  return [
    {
      text: `${String(s.leased_partitions)}/${String(s.partitions)} partitions leased`,
      color: free ? "var(--bad)" : undefined,
    },
    { text: `${fmtNum(s.pending_events, 0)} pending event${s.pending_events === 1 ? "" : "s"}` },
  ];
}

interface DrawingProps {
  sum: ClusterSummary | null;
  nodes: ClusterNode[];
  l: ClusterLayout;
  narrow: boolean;
  selected: string | undefined;
  onSelect: (id: string) => void;
}

// usePlaces is where the boxes are, after the drags of the user. The places
// are not saved: a reload puts the boxes back.
function usePlaces(l: ClusterLayout): { drag: Drag; rect: (id: string, r: Rect) => Rect } {
  const home = new Map([...l.boxes, [STORAGE, l.storage] as const]);
  const put = (id: string, off: [number, number]): [number, number] => {
    const b = home.get(id);
    return b ? keepIn([b.x, b.y], off, [l.width, l.height], [b.w, b.h]) : off;
  };
  const drag = useDrag(l.width, put);
  return {
    drag,
    rect: (id, r) => {
      const [dx, dy] = put(id, drag.offset(id));
      return { ...r, x: r.x + dx, y: r.y + dy };
    },
  };
}

function openPartitions(): void {
  location.hash = "#/cluster?tab=partitions";
}

function InstanceBox(props: {
  n: ClusterNode;
  r: Rect;
  selected: boolean;
  onClick: () => void;
  onGrab: (e: PointerEvent) => void;
}): JSX.Element {
  const { n } = props;
  return (
    <Box
      r={props.r}
      title={n.title}
      lines={[
        { text: n.stat },
        { text: n.status, color: n.tone === "ok" ? undefined : COLOR[n.tone] },
      ]}
      tip={n.tip}
      stroke={n.idle && n.tone === "ok" ? "var(--text-muted)" : COLOR[n.tone]}
      strong={n.group === "main" && !n.idle}
      dashed={n.tone === "bad"}
      selected={props.selected}
      onClick={props.onClick}
      onGrab={props.onGrab}
    />
  );
}

function Titles({ l }: { l: ClusterLayout }): JSX.Element {
  return (
    <>
      {TITLES.map(([g, title]) => {
        const [x, y] = l.titles[g];
        return (
          <text key={g} x={x + 1} y={y} font-size="11" fill="var(--text-secondary)">
            {title}
          </text>
        );
      })}
    </>
  );
}

function Drawing(props: DrawingProps): JSX.Element {
  const { nodes, l, narrow, selected } = props;
  const { drag, rect } = usePlaces(l);
  const svg = useBlockScroll(drag.blockScroll);
  const storage = rect(STORAGE, l.storage);
  const placed = nodes.flatMap((n) => {
    const r = l.boxes.get(n.id);
    return r ? [{ n, r: n.kind === "instance" ? rect(n.id, r) : r }] : [];
  });
  // A drag is not a click.
  const click = (f: () => void) => (): void => {
    if (!drag.wasMoved()) {
      f();
    }
  };
  const grab =
    (id: string) =>
    (e: PointerEvent): void => {
      drag.start(id, e);
    };
  return (
    <svg
      ref={svg}
      viewBox={`0 0 ${String(l.width)} ${String(l.height)}`}
      width="100%"
      style={{ maxWidth: `${String(narrow ? 460 : l.width)}px` }}
      role="group"
      aria-label="Cluster diagram"
      class={"map-svg" + (drag.active ? " dragging" : "")}
      onPointerMove={drag.move}
      onPointerUp={drag.end}
      onPointerCancel={drag.end}
      onPointerLeave={drag.end}
    >
      <Titles l={l} />
      {placed
        .filter(({ n }) => n.kind === "instance")
        .toSorted((a, b) => lineOrder(a.n) - lineOrder(b.n))
        .map(({ n, r }) => (
          <Line
            key={n.id}
            n={n}
            d={linePath(storage, r, n.group, narrow)}
            dim={!!selected && selected !== n.id}
          />
        ))}
      <Box
        r={storage}
        title="Shared storage"
        lines={storageLines(props.sum)}
        tip="Shared storage: open the partitions"
        stroke="var(--text-muted)"
        onClick={click(openPartitions)}
        onGrab={grab(STORAGE)}
      />
      {placed.map(({ n, r }) =>
        n.kind === "instance" ? (
          <InstanceBox
            key={n.id}
            n={n}
            r={r}
            selected={n.id === selected}
            onClick={click(() => {
              props.onSelect(n.id);
            })}
            onGrab={grab(n.id)}
          />
        ) : (
          <Note key={n.id} n={n} r={r} />
        ),
      )}
    </svg>
  );
}

export function ClusterDiagram(props: {
  sum: ClusterSummary | null;
  list: Instance[];
  rates: Map<string, number | null>;
  selected: string | undefined;
  onSelect: (id: string) => void;
}): JSX.Element {
  const { list, rates } = props;
  const narrow = useNarrow();
  const [frame, vp] = useViewport();
  const main = groupNodes(list, "main", rates);
  const ingestor = groupNodes(list, "ingestor", rates);
  const analyzer = groupNodes(list, "analyzer", rates);
  const ids = (ns: ClusterNode[]): string[] => ns.map((n) => n.id);
  const l = layoutCluster(
    { main: ids(main), ingestor: ids(ingestor), analyzer: ids(analyzer) },
    narrow,
  );
  return (
    <div class="card flush">
      <div class="head">
        <h2 class="lead">
          Diagram
          <Help doc="cluster.md">
            No process calls another one: all use the shared storage. The ingestors write the
            events, the analyzers read them and write the captures and the findings, and Main reads
            the results and the heartbeats. The dots show the direction. A dashed line has a late
            heartbeat. Click a box for its detail, or drag it.
          </Help>
        </h2>
      </div>
      <div class="map-scroll" {...scrollRegion("Cluster diagram")}>
        <div class={"map-frame" + (vp.view.k > 1 ? " zoomed" : "")} ref={frame}>
          <div class={"map-stage" + (vp.smooth ? " smooth" : "")} style={stageStyle(vp.view)}>
            <Drawing
              sum={props.sum}
              nodes={[...main, ...ingestor, ...analyzer]}
              l={l}
              narrow={narrow}
              selected={props.selected}
              onSelect={props.onSelect}
            />
          </div>
        </div>
      </div>
      <div class="map-foot">
        <ZoomBar vp={vp} label="cluster diagram" />
      </div>
    </div>
  );
}
