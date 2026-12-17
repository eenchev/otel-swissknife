import type { JSX } from "preact";

import { TimeChart } from "../components/chart";
import { CaptureTable, DestTable } from "../components/tables";
import { Banner, ErrorBanner, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { ago, fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { Overview as OverviewData, ReceiverStatus, SignalSummary } from "../lib/types";
import { SIGNAL_TITLES } from "../lib/types";
import { buildGraph, type MapReport } from "../lib/pipemap";
import { Graph } from "./pipelineMap";

const big = { fontSize: "20px", fontWeight: 600 };

function SignalCard({ s }: { s: SignalSummary }): JSX.Element {
  const footer = [
    s.error_items ? fmtNum(s.error_items) + " error items" : "",
    s.rejected ? fmtNum(s.rejected) + " rejected requests" : "",
    fmtBytes(s.bytes) + " received",
  ].filter(Boolean);
  return (
    <a class="card" href={"#/" + s.signal} style={{ color: "inherit", textDecoration: "none" }}>
      <div class="head">
        <h2>{SIGNAL_TITLES[s.signal]}</h2>
        <span class="hint">{s.last_seen ? "last " + ago(s.last_seen) : "no data yet"}</span>
      </div>
      <div class="tiles" style={{ gridTemplateColumns: "repeat(3,1fr)" }}>
        <div>
          <div class="muted small">{s.item_noun}/s</div>
          <div style={big}>{fmtNum(s.items_per_sec)}</div>
        </div>
        <div>
          <div class="muted small">requests/s</div>
          <div style={big}>{fmtNum(s.requests_per_sec)}</div>
        </div>
        <div>
          <div class="muted small" title={"total " + s.item_noun}>
            total
          </div>
          <div style={big}>{fmtNum(s.items)}</div>
        </div>
      </div>
      <div style={{ marginTop: "10px" }}>
        <TimeChart
          points={s.history}
          value={(p) => p.items}
          unit={s.item_noun + "/s"}
          height={60}
          compact
          label={s.item_noun + " per second, last minute"}
        />
      </div>
      <div class="hint" style={{ marginTop: "6px" }}>
        {footer.join(" · ")}
      </div>
    </a>
  );
}

const RECEIVER_NAMES: Record<string, string> = {
  grpc: "OTLP/gRPC",
  http: "OTLP/HTTP",
  arrow: "OTel Arrow",
  jaeger_compact: "Jaeger UDP compact",
  jaeger_binary: "Jaeger UDP binary",
  kafka: "Kafka",
};

function ReceiverPill({ r }: { r: ReceiverStatus }): JSX.Element {
  if (r.running) {
    return <Pill state="ok">{r.kind === "kafka" ? "consuming" : "listening"}</Pill>;
  }
  return r.error ? <Pill state="error">error</Pill> : <Pill state="disabled">off</Pill>;
}

function Receivers({ receivers }: { receivers: ReceiverStatus[] }): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>Receivers</h2>
        <a href="#/settings">Manage</a>
      </div>
      <table>
        <tbody>
          {receivers.map((r) => [
            <tr key={r.kind}>
              <td>{RECEIVER_NAMES[r.kind] ?? r.kind}</td>
              <td class="mono">{r.address ?? (r.config.listen || "–")}</td>
              <td>
                <ReceiverPill r={r} />
              </td>
            </tr>,
            r.error && (
              <tr key={r.kind + "-err"}>
                <td colSpan={3} class="small" style={{ color: "var(--bad)" }}>
                  {r.error}
                </td>
              </tr>
            ),
          ])}
        </tbody>
      </table>
    </div>
  );
}

// FlowCard shows the pipeline map, cut to the biggest boxes.
function FlowCard({ live }: { live: boolean }): JSX.Element | null {
  const [rep] = usePoll(() => api<MapReport>("/map"), [], 3000, live);
  if (!rep || rep.flows.length === 0) {
    return null;
  }
  return (
    <div class="card">
      <div class="head">
        <h2>Data flow</h2>
        <a href="#/map">Open the map</a>
      </div>
      <Graph g={buildGraph(rep)} maxRows={5} />
    </div>
  );
}

export function Overview({ live }: { live: boolean }): JSX.Element {
  const [data, err] = usePoll(() => api<OverviewData>("/stats/overview"), [], 2000, live);
  if (err) {
    return <ErrorBanner text={err} />;
  }
  if (!data) {
    return <Loading />;
  }
  return (
    <div class="stack">
      {data.destinations.length === 0 && (
        <Banner>
          No destinations configured: received data is inspected and then dropped (sink mode).{" "}
          <a href="#/destinations">Add a destination</a>.
        </Banner>
      )}
      {data.inspection.dropped > 0 && (
        <Banner>
          {fmtNum(data.inspection.dropped)} requests were forwarded but not inspected because the
          inspection queue was full.
        </Banner>
      )}
      <div class="signal-row">
        {data.signals.map((s) => (
          <SignalCard key={s.signal} s={s} />
        ))}
      </div>
      <FlowCard live={live} />
      <div class="row">
        <div class="card flush" style={{ flex: "2 1 500px" }}>
          <div class="head">
            <h2>Destinations</h2>
            <span class="inline">
              <span class="hint">
                response mode: <b>{data.mode}</b>
              </span>
              <a href="#/destinations">Manage</a>
            </span>
          </div>
          <DestTable dests={data.destinations} />
        </div>
        <Receivers receivers={data.receivers} />
      </div>
      <div class="card flush">
        <div class="head">
          <h2>Captures</h2>
        </div>
        <CaptureTable caps={data.captures} />
      </div>
    </div>
  );
}
