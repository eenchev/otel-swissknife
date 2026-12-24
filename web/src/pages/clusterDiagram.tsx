// The diagram of the processes of a distributed setup (docs/cluster.md#ui):
// Main, the ingestors and the analyzers, each with a line to the shared
// storage, because no process calls another one.
import type { JSX } from "preact";
import { useRef, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { scrollRegion } from "../components/ui";
import { stageStyle, useViewport, ZoomBar } from "../components/zoom";
import {
  type ClusterLayout,
  glide,
  type Group,
  layoutCluster,
  layoutKey,
  linePath,
  type Rect,
  STORAGE,
} from "../lib/clusterLayout";
import { type ClusterNode, groupNodes, shorten, type Tone } from "../lib/clusterNodes";
import type { ClusterSummary, Instance } from "../lib/clusterTypes";
import { fmtNum } from "../lib/format";
import { useNarrow } from "../lib/hooks";
import { ease, useSettle } from "../lib/tween";
import { type Moves, useDrag, useMoves } from "./mapDrag";

const TITLES: [Group, string][] = [
  ["main", "Main"],
  ["ingestor", "Ingestors"],
  ["analyzer", "Analyzers"],
];

const COLOR: Record<Tone, string> = {
  ok: "var(--accent)",
  warn: "var(--warn)",
  bad: "var(--bad)",
  gone: "var(--text-muted)",
  none: "var(--border)",
};

interface BoxProps {
  r: Rect;
  title: string;
  lines: TextLine[];
  tip: string;
  stroke: string;
  strong?: boolean;
  dashed?: boolean;
  faded?: boolean;
  selected?: boolean | undefined;
  held: boolean;
  onClick: () => void;
  onGrab: (e: PointerEvent) => void;
}

function Box(props: BoxProps): JSX.Element {
  const { r, selected } = props;
  const max = Math.floor((r.w - 18) / 6.6);
  return (
    <g
      class={"map-node clickable" + (props.held ? " held" : "")}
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
      opacity={props.faded ? 0.65 : 1}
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
        <g key={i}>
          {l.dot && <circle cx={r.x + 13.5} cy={r.y + 27.5 + i * 13} r="3" fill={l.dot} />}
          <text
            x={r.x + (l.dot ? 21 : 10)}
            y={r.y + 31 + i * 13}
            font-size="10"
            fill={l.color ?? "var(--text-secondary)"}
          >
            {shorten(l.text, Math.floor((r.w - 18) / 4.9))}
          </text>
        </g>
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

// lineOrder puts the live lines on top: on a phone the lines share a part,
// and a late process must not colour the part of the others.
const lineOrder = (n: ClusterNode): number => {
  if (n.late) {
    return ["gone", "bad", "warn"].indexOf(n.tone);
  }
  return n.idle ? 3 : 4;
};

// faint is a quiet color that covers the lines under it.
const faint = (color: string): string => `color-mix(in srgb, ${color} 55%, var(--surface-1))`;

// Line joins a box to the storage. The dots run as the data does: from an
// ingestor to the storage, and from the storage to the others. A standby
// Main has no dots, and a process with a late heartbeat a dashed line.
function Line(props: { n: ClusterNode; d: string; dim: boolean }): JSX.Element {
  const { n, d } = props;
  const late = n.late;
  const opacity = props.dim ? 0.15 : 1;
  const color = late ? COLOR[n.tone] : faint(COLOR.ok);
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

interface TextLine {
  text: string;
  color?: string | undefined;
  /** dot is the color of a dot before the text: the health. */
  dot?: string;
}

/** storageNames tell which storage it is: "S3 · bucket/prefix", then the region and the host. */
export function storageNames(s: ClusterSummary["storage"]): string[] {
  if (s.type !== "s3") {
    return [["File", s.dir].filter(Boolean).join(" · ")];
  }
  const path = [s.bucket, s.prefix?.replace(/\/+$/, "")].filter(Boolean).join("/");
  return [`S3 · ${path}`, [s.region, s.endpoint].filter(Boolean).join(" · ")].filter(Boolean);
}

function storageLines(s: ClusterSummary | null): TextLine[] {
  if (!s) {
    return [];
  }
  const free = s.leased_partitions < s.partitions;
  return [
    ...(s.kafka_topic ? [{ text: `Kafka · ${s.kafka_topic}` }] : []),
    ...storageNames(s.storage).map((text) => ({ text })),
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
  moves: Moves;
  selected: string | undefined;
  onSelect: (id: string) => void;
}

// useGlide is the layout to draw now: when a process comes or goes, the
// boxes glide to their new places, and a new box starts at its own.
function useGlide(l: ClusterLayout): ClusterLayout {
  const key = layoutKey(l);
  const [p, was] = useSettle(key);
  const [last, setLast] = useState({ key, l, from: l });
  let from = last.from;
  if (last.key !== key) {
    from = glide(from, last.l, ease(was)); // what the last frame drew
    setLast({ key, l, from });
  }
  return glide(from, l, ease(p));
}

function openPartitions(): void {
  location.hash = "#/cluster?tab=partitions";
}

function InstanceBox(props: {
  n: ClusterNode;
  r: Rect;
  selected: boolean;
  held: boolean;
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
        {
          text: n.status,
          dot: n.tone === "ok" ? "var(--good)" : COLOR[n.tone],
          color: n.tone === "ok" || n.tone === "gone" ? undefined : COLOR[n.tone],
        },
      ]}
      tip={n.tip}
      stroke={COLOR[n.tone]}
      faded={n.tone === "gone"}
      strong={n.group === "main" && !n.idle && !n.gone}
      dashed={n.gone}
      selected={props.selected}
      held={props.held}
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
  const { nodes, narrow, selected } = props;
  const l = useGlide(props.l);
  const home = new Map([...l.boxes, [STORAGE, l.storage] as const]);
  const svgRef = useRef<SVGSVGElement>(null);
  const drag = useDrag(svgRef, { width: l.width, height: l.height, home }, props.moves);
  const rect = (id: string, r: Rect): Rect => {
    const [dx, dy] = drag.offset(id);
    return { ...r, x: r.x + dx, y: r.y + dy };
  };
  const storage = rect(STORAGE, l.storage);
  const title = props.sum?.kafka_topic ? "Kafka log, shared storage" : "Shared storage";
  const placed = nodes.flatMap((n) => {
    const r = l.boxes.get(n.id);
    return r ? [{ n, r: n.kind === "instance" ? rect(n.id, r) : r }] : [];
  });
  const grab =
    (id: string) =>
    (e: PointerEvent): void => {
      drag.start(id, e);
    };
  return (
    <svg
      ref={svgRef}
      viewBox={`0 0 ${String(l.width)} ${String(l.height)}`}
      width="100%"
      style={{ maxWidth: `${String(narrow ? 460 : l.width)}px` }}
      role="group"
      aria-label="Cluster diagram"
      class={"map-svg" + (drag.held ? " dragging" : "")}
      {...drag.handlers}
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
        title={title}
        lines={storageLines(props.sum)}
        tip={[title, ...(props.sum ? storageNames(props.sum.storage) : [])].join(", ")}
        stroke="var(--text-muted)"
        held={drag.held === STORAGE}
        onClick={openPartitions}
        onGrab={grab(STORAGE)}
      />
      {placed.map(({ n, r }) =>
        n.kind === "instance" ? (
          <InstanceBox
            key={n.id}
            n={n}
            r={r}
            selected={n.id === selected}
            held={drag.held === n.id}
            onClick={() => {
              props.onSelect(n.id);
            }}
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
  // The phone has another layout, so it has its own places.
  const moves = useMoves();
  const phoneMoves = useMoves();
  const showGone = props.sum?.show_gone_ns ?? 0;
  const main = groupNodes(list, "main", rates, showGone);
  const ingestor = groupNodes(list, "ingestor", rates, showGone);
  const analyzer = groupNodes(list, "analyzer", rates, showGone);
  const ids = (ns: ClusterNode[]): string[] => ns.map((n) => n.id);
  const l = layoutCluster(
    { main: ids(main), ingestor: ids(ingestor), analyzer: ids(analyzer) },
    narrow,
    storageLines(props.sum).length,
  );
  return (
    <div class="card flush">
      <div class="head">
        <h2 class="lead">
          Diagram
          <Help doc="cluster.md">
            No process calls another one: all use the shared storage, and the Kafka log when the
            setup has one. The ingestors write the events, the analyzers read them and write the
            captures and the findings, and Main reads the results and the heartbeats. The dots show
            the direction. A dashed line has a late heartbeat. Click a box for its detail, or drag
            it.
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
              key={narrow ? "phone" : "desktop"}
              narrow={narrow}
              moves={narrow ? phoneMoves : moves}
              selected={props.selected}
              onSelect={props.onSelect}
            />
          </div>
        </div>
      </div>
      <div class="map-foot">
        <ZoomBar vp={vp} label="cluster diagram" moves={narrow ? phoneMoves : moves} />
      </div>
    </div>
  );
}
