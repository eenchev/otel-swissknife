// The live map of the data flows: services → senders → receivers →
// destinations.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { ago, fmtNum } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import {
  buildGraph,
  flowKey,
  matches,
  type MapEdge,
  type MapFlow,
  type MapGraph,
  type MapNode,
  type MapReport,
  senderOf,
  serviceOf,
} from "../lib/pipemap";
import { SIGNALS, SIGNAL_TITLES } from "../lib/types";

const COL_X = [0, 270, 540, 810];
const NODE_W = 190;
const NODE_H = 34;
const GAP = 10;
const TITLES = ["Services", "Senders", "Receivers", "Destinations"];

const y = (i: number): number => 24 + i * (NODE_H + GAP);

function nodeStroke(n: MapNode, selected: boolean): string {
  if (n.health === "failing") {
    return "var(--bad)";
  }
  if (selected) {
    return "var(--text-primary)";
  }
  return n.active ? "var(--accent)" : "var(--border)";
}

function nodeHint(n: MapNode): string {
  const rate = n.active && n.rate > 0 ? `${fmtNum(n.rate)}/s` : "";
  return [n.hint, `${fmtNum(n.items)} items`, rate].filter(Boolean).join(" · ");
}

function Node(props: {
  n: MapNode;
  x: number;
  i: number;
  selected: boolean;
  onSelect?: (id: string) => void;
}): JSX.Element {
  const { n, x, i, selected, onSelect } = props;
  const label = n.label.length > 28 ? n.label.slice(0, 27) + "…" : n.label;
  const failing = n.health === "failing" ? " (failing)" : "";
  return (
    <g
      class={onSelect ? "map-node clickable" : "map-node"}
      onClick={() => onSelect?.(n.id)}
      role={onSelect ? "button" : undefined}
      aria-pressed={onSelect ? selected : undefined}
      aria-label={onSelect ? `${n.label}${failing}` : undefined}
    >
      <title>{`${n.label}${failing}: ${nodeHint(n)}${n.active ? "" : " (no items in the last minute)"}`}</title>
      <rect
        x={x}
        y={y(i)}
        width={NODE_W}
        height={NODE_H}
        rx={6}
        fill={selected ? "var(--surface-2)" : "var(--surface-1)"}
        stroke={nodeStroke(n, selected)}
        stroke-width={n.active || selected ? 1.5 : 1}
        stroke-dasharray={n.active ? undefined : "4 3"}
      />
      <text x={x + 8} y={y(i) + 15} font-size="12" fill="var(--text-primary)">
        {label}
      </text>
      <text x={x + 8} y={y(i) + 28} font-size="10" fill="var(--text-muted)">
        {nodeHint(n)}
      </text>
    </g>
  );
}

function Edge(props: {
  e: MapEdge;
  pos: Map<string, [number, number]>;
  max: number;
  dim: boolean;
}): JSX.Element | null {
  const { e, pos, max, dim } = props;
  const a = pos.get(e.from);
  const b = pos.get(e.to);
  if (!a || !b) {
    return null;
  }
  const [x1, y1] = [a[0] + NODE_W, a[1] + NODE_H / 2];
  const [x2, y2] = [b[0], b[1] + NODE_H / 2];
  const mid = (x1 + x2) / 2;
  const d = `M${String(x1)},${String(y1)} C${String(mid)},${String(y1)} ${String(mid)},${String(y2)} ${String(x2)},${String(y2)}`;
  return (
    <g opacity={dim ? 0.15 : 1}>
      <path
        d={d}
        fill="none"
        stroke={e.active ? "var(--accent)" : "var(--text-muted)"}
        stroke-opacity={e.active ? 0.6 : 0.4}
        stroke-width={1 + (5 * e.items) / Math.max(1, max)}
        stroke-dasharray={e.active ? undefined : "4 3"}
      />
      {e.active && <path d={d} class="map-flow" fill="none" />}
    </g>
  );
}

// Graph draws the columns. maxRows cuts long columns (with a "+N more"
// line); onSelect makes the boxes buttons, and selected dims the lines
// that do not touch the selected box.
export function Graph(props: {
  g: MapGraph;
  maxRows?: number;
  selected?: string;
  onSelect?: (id: string) => void;
}): JSX.Element {
  const { g, maxRows = Infinity, selected, onSelect } = props;
  const cols = g.columns.map((c) => c.slice(0, maxRows));
  const pos = new Map<string, [number, number]>();
  cols.forEach((col, c) => {
    col.forEach((n, i) => pos.set(n.id, [COL_X[c] ?? 0, y(i)]));
  });
  const more = g.columns.map((c) => c.length - Math.min(c.length, maxRows));
  const rows = Math.max(1, ...cols.map((c) => c.length)) + (more.some((m) => m > 0) ? 1 : 0);
  const max = Math.max(1, ...g.edges.map((e) => e.items));
  return (
    <svg viewBox={`0 0 1000 ${String(y(rows))}`} width="100%" role="img" aria-label="Pipeline map">
      {TITLES.map((t, c) => (
        <text key={t} x={COL_X[c]} y={14} font-size="11" fill="var(--text-secondary)">
          {t}
        </text>
      ))}
      {g.edges.map((e) => (
        <Edge
          key={e.from + e.to}
          e={e}
          pos={pos}
          max={max}
          dim={!!selected && e.from !== selected && e.to !== selected}
        />
      ))}
      {cols.map((col, c) =>
        col.map((n, i) => (
          <Node
            key={n.id}
            n={n}
            x={COL_X[c] ?? 0}
            i={i}
            selected={n.id === selected}
            onSelect={onSelect}
          />
        )),
      )}
      {more.map((m, c) =>
        m > 0 ? (
          <text
            key={c}
            x={COL_X[c]}
            y={y(cols[c]?.length ?? 0) + 14}
            font-size="11"
            fill="var(--text-muted)"
          >
            +{m} more
          </text>
        ) : null,
      )}
    </svg>
  );
}

function Flows(props: { rep: MapReport; flows: MapFlow[] }): JSX.Element {
  return (
    <table>
      <thead>
        <tr>
          <th>Signal</th>
          <th>Service</th>
          <th>Sender</th>
          <th>Receiver</th>
          <th class="num">Items</th>
          <th class="num">Items/s</th>
          <th class="num">Requests</th>
          <th>Last seen</th>
        </tr>
      </thead>
      <tbody>
        {props.flows.map((f) => (
          <tr key={flowKey(f)}>
            <td>
              <Pill state={f.active ? "ok" : "disabled"}>{f.signal}</Pill>
            </td>
            <td class="mono trunc">{serviceOf(f)}</td>
            <td class="small trunc">{senderOf(f)}</td>
            <td class="small">{f.transport}</td>
            <td class="num">{fmtNum(f.items)}</td>
            <td class="num">{fmtNum(f.rate)}</td>
            <td class="num">{fmtNum(f.requests)}</td>
            <td class="small hint">{ago(f.last_seen)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function FlowsHead(props: { selected?: string; clear: () => void }): JSX.Element {
  if (!props.selected) {
    return <div class="hint map-hint">Click a box to see only its flows.</div>;
  }
  return (
    <div class="hint map-hint">
      Only the flows through <b>{props.selected.slice(2)}</b>.{" "}
      <button class="ghost small" onClick={props.clear}>
        Show all
      </button>
    </div>
  );
}

export function PipelineMap(props: { live: boolean }): JSX.Element {
  const [signal, setSignal] = useState("");
  const [selected, setSelected] = useState<string | undefined>();
  const [rep, err, reload] = usePoll(
    () => api<MapReport>(signal ? `/map?signal=${signal}` : "/map"),
    [signal],
    3000,
    props.live,
  );
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const clear = async (): Promise<void> => {
    await api("/map", { method: "DELETE" });
    reload();
  };
  return (
    <div class="card flush">
      <div class="head">
        <h2>Data flow</h2>
        <span class="hint" style={{ flex: 1 }}>
          {rep.flows.length} flows · dashed: no items in the last minute
          {rep.overflow > 0 && ` · ${fmtNum(rep.overflow)} items of flows not listed`}
        </span>
        <select
          aria-label="Signal"
          value={signal}
          onChange={(e) => {
            setSignal(inputValue(e));
          }}
        >
          <option value="">All signals</option>
          {SIGNALS.map((s) => (
            <option key={s} value={s}>
              {SIGNAL_TITLES[s]}
            </option>
          ))}
        </select>
        <button class="ghost small" onClick={() => void clear()}>
          Clear
        </button>
      </div>
      {rep.flows.length === 0 ? (
        <div class="empty">No data yet. Point an exporter to a receiver of the proxy.</div>
      ) : (
        <>
          <div style={{ padding: "8px 12px" }}>
            <Graph
              g={buildGraph(rep)}
              selected={selected}
              onSelect={(id) => {
                setSelected(id === selected ? undefined : id);
              }}
            />
          </div>
          <FlowsHead
            selected={selected}
            clear={() => {
              setSelected(undefined);
            }}
          />
          <Flows
            rep={rep}
            flows={selected ? rep.flows.filter((f) => matches(f, selected, rep)) : rep.flows}
          />
        </>
      )}
    </div>
  );
}
