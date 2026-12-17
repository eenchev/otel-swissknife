// The live map of the data flows: services → senders → receivers →
// destinations.
import type { JSX } from "preact";
import { useRef, useState } from "preact/hooks";

import { ErrorBanner, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { ago, fmtNum } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import {
  buildGraph,
  flowKey,
  type MapEdge,
  type MapGraph,
  type MapNode,
  type MapReport,
  rates,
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

function nodeStroke(n: MapNode): string {
  if (n.health === "failing") {
    return "var(--bad)";
  }
  return n.active ? "var(--accent)" : "var(--border)";
}

function Node(props: { n: MapNode; x: number; i: number }): JSX.Element {
  const { n, x, i } = props;
  const label = n.label.length > 28 ? n.label.slice(0, 27) + "…" : n.label;
  return (
    <g>
      <title>{`${n.label}: ${fmtNum(n.items)} items${n.active ? "" : " (no items in the last minute)"}`}</title>
      <rect
        x={x}
        y={y(i)}
        width={NODE_W}
        height={NODE_H}
        rx={6}
        fill="var(--surface-1)"
        stroke={nodeStroke(n)}
        stroke-width={n.active ? 1.5 : 1}
        stroke-dasharray={n.active ? undefined : "4 3"}
      />
      <text x={x + 8} y={y(i) + 15} font-size="12" fill="var(--text-primary)">
        {label}
      </text>
      <text x={x + 8} y={y(i) + 28} font-size="10" fill="var(--text-muted)">
        {[n.hint, `${fmtNum(n.items)} items`].filter(Boolean).join(" · ")}
      </text>
    </g>
  );
}

function Edge(props: { e: MapEdge; pos: Map<string, [number, number]>; max: number }): JSX.Element | null {
  const { e, pos, max } = props;
  const a = pos.get(e.from);
  const b = pos.get(e.to);
  if (!a || !b) {
    return null;
  }
  const [x1, y1] = [a[0] + NODE_W, a[1] + NODE_H / 2];
  const [x2, y2] = [b[0], b[1] + NODE_H / 2];
  const mid = (x1 + x2) / 2;
  return (
    <path
      d={`M${String(x1)},${String(y1)} C${String(mid)},${String(y1)} ${String(mid)},${String(y2)} ${String(x2)},${String(y2)}`}
      fill="none"
      stroke={e.active ? "var(--accent)" : "var(--text-muted)"}
      stroke-opacity={e.active ? 0.6 : 0.4}
      stroke-width={1 + (5 * e.items) / Math.max(1, max)}
      stroke-dasharray={e.active ? undefined : "4 3"}
    />
  );
}

export function Graph({ g }: { g: MapGraph }): JSX.Element {
  const pos = new Map<string, [number, number]>();
  g.columns.forEach((col, c) => {
    col.forEach((n, i) => pos.set(n.id, [COL_X[c] ?? 0, y(i)]));
  });
  const rows = Math.max(1, ...g.columns.map((c) => c.length));
  const max = Math.max(1, ...g.edges.map((e) => e.items));
  return (
    <svg viewBox={`0 0 1000 ${String(y(rows))}`} width="100%" role="img" aria-label="Pipeline map">
      {TITLES.map((t, c) => (
        <text key={t} x={COL_X[c]} y={14} font-size="11" fill="var(--text-secondary)">
          {t}
        </text>
      ))}
      {g.edges.map((e) => (
        <Edge key={e.from + e.to} e={e} pos={pos} max={max} />
      ))}
      {g.columns.map((col, c) => col.map((n, i) => <Node key={n.id} n={n} x={COL_X[c] ?? 0} i={i} />))}
    </svg>
  );
}

function Flows(props: { rep: MapReport; rate: Map<string, number> }): JSX.Element {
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
        {props.rep.flows.map((f) => (
          <tr key={flowKey(f)}>
            <td>
              <Pill state={f.active ? "ok" : "disabled"}>{f.signal}</Pill>
            </td>
            <td class="mono trunc">{serviceOf(f)}</td>
            <td class="small trunc">{senderOf(f)}</td>
            <td class="small">{f.transport}</td>
            <td class="num">{fmtNum(f.items)}</td>
            <td class="num">{fmtNum(props.rate.get(flowKey(f)))}</td>
            <td class="num">{fmtNum(f.requests)}</td>
            <td class="small hint">{ago(f.last_seen)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function PipelineMap(props: { live: boolean }): JSX.Element {
  const [signal, setSignal] = useState("");
  const prev = useRef<{ rep: MapReport; at: number } | null>(null);
  const [rate, setRate] = useState(new Map<string, number>());
  const [rep, err, reload] = usePoll(
    async () => {
      const r = await api<MapReport>(signal ? `/map?signal=${signal}` : "/map");
      const now = Date.now();
      setRate(rates(prev.current?.rep ?? null, r, (now - (prev.current?.at ?? now)) / 1000));
      prev.current = { rep: r, at: now };
      return r;
    },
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
        <h3>
          Pipeline map · {rep.flows.length} flows · dashed: no items in the last minute
          {rep.overflow > 0 && ` · ${fmtNum(rep.overflow)} items of flows not listed`}
        </h3>
        <select
          aria-label="Signal"
          value={signal}
          onChange={(e) => {
            prev.current = null;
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
            <Graph g={buildGraph(rep)} />
          </div>
          <Flows rep={rep} rate={rate} />
        </>
      )}
    </div>
  );
}
