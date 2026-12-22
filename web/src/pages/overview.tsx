import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { TimeChart } from "../components/chart";
import { CaptureTable, DestStatusList } from "../components/tables";
import { Banner, ErrorBanner, HeadAction, Loading, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ago, fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { Overview as OverviewData, ReceiverStatus, SignalSummary } from "../lib/types";
import { SIGNAL_TITLES } from "../lib/types";
import { MainOverview } from "./mainOverview";
import { PipelineMap } from "./pipelineMap";
import { ResponseMode } from "./responseMode";

export function SignalCard({ s }: { s: SignalSummary }): JSX.Element {
  const footer = [
    s.error_items ? fmtNum(s.error_items) + " error items" : "",
    s.rejected ? fmtNum(s.rejected) + " rejected requests" : "",
    fmtBytes(s.bytes) + " received",
  ].filter(Boolean);
  return (
    <a class="card signal-card plain-link" href={"#/" + s.signal}>
      <div class="head">
        <h2 class="lead">{SIGNAL_TITLES[s.signal]}</h2>
        <span class="hint">{s.last_seen ? "last: " + ago(s.last_seen) : "no data yet"}</span>
      </div>
      <div class="signal-stats">
        <div>
          <div class="label" title={s.item_noun + " per second"}>
            {s.item_noun}/s
          </div>
          <div class="value">{fmtNum(s.items_per_sec)}</div>
        </div>
        <div>
          <div class="label">requests/s</div>
          <div class="value">{fmtNum(s.requests_per_sec)}</div>
        </div>
        <div>
          <div class="label" title={"total " + s.item_noun}>
            total
          </div>
          <div class="value">{fmtNum(s.items)}</div>
        </div>
      </div>
      <div class="mt-3">
        <TimeChart
          points={s.history}
          value={(p) => p.items}
          unit={s.item_noun + "/s"}
          height={60}
          compact
          label={s.item_noun + " per second, last minute"}
        />
      </div>
      <div class="hint mt-2">{footer.join(" · ")}</div>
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

// enabled tells if a receiver is on: it runs, or it tried to start and failed.
export function enabled(r: ReceiverStatus): boolean {
  return r.running || !!r.error;
}

export function Receivers({ receivers }: { receivers: ReceiverStatus[] }): JSX.Element {
  const shown = receivers.filter(enabled);
  return (
    <div class="card flush">
      <div class="head">
        <h2 class="lead">Receivers</h2>
        <HeadAction icon="manage" label="Manage" href="#/pipeline?stage=receivers" />
      </div>
      {shown.length === 0 && <div class="empty">No receiver is on.</div>}
      <table>
        <tbody>
          {shown.map((r) => [
            <tr key={r.kind}>
              <td>{RECEIVER_NAMES[r.kind] ?? r.kind}</td>
              <td class="mono">{r.address ?? (r.config.listen || "–")}</td>
              <td>
                <ReceiverPill r={r} />
              </td>
            </tr>,
            r.error && (
              <tr key={r.kind + "-err"}>
                <td colSpan={3} class="small text-bad">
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

// PipelineState is the destinations with the answer mode, and the receivers.
function PipelineState(props: { data: OverviewData; reload: () => void }): JSX.Element {
  const { data, reload } = props;
  const [msg, setMsg] = useState<string | null>(null);
  return (
    <>
      <ErrorBanner text={msg} />
      <div class="row">
        <div class="card flush grow-wide">
          <div class="head">
            <h2 class="lead">Destinations</h2>
            <span class="head-tools">
              <ResponseMode
                mode={data.mode}
                onChange={(m) => {
                  setMsg(null);
                  api("/settings", { method: "PUT", body: { response_mode: m } }).then(
                    reload,
                    (e: unknown) => {
                      setMsg(message(e));
                    },
                  );
                }}
              />
            </span>
            <HeadAction icon="manage" label="Manage" href="#/pipeline?stage=destinations" />
          </div>
          <DestStatusList dests={data.destinations} />
        </div>
        <Receivers receivers={data.receivers} />
      </div>
    </>
  );
}

export function Overview({ live }: { live: boolean }): JSX.Element {
  const [data, err, reload] = usePoll(() => api<OverviewData>("/stats/overview"), [], 2000, live);
  if (err) {
    return <ErrorBanner text={err} />;
  }
  if (!data) {
    return <Loading />;
  }
  const signals = (
    <div class="signal-row">
      {data.signals.map((s) => (
        <SignalCard key={s.signal} s={s} />
      ))}
    </div>
  );
  const pipeline = <PipelineState data={data} reload={reload} />;
  if (data.role === "main") {
    return (
      <MainOverview live={live} captures={data.captures} signals={signals} pipeline={pipeline} />
    );
  }
  return (
    <div class="stack">
      {data.destinations.length === 0 && (
        <Banner>
          No destinations configured: received data is inspected and then dropped (sink mode).{" "}
          <a href="#/pipeline?stage=destinations">Add a destination</a>.
        </Banner>
      )}
      {data.inspection.dropped > 0 && (
        <Banner>
          {fmtNum(data.inspection.dropped)} requests were forwarded but not inspected because the
          inspection queue was full.
        </Banner>
      )}
      {signals}
      <PipelineMap live={live} />
      {pipeline}
      <div class="card flush">
        <div class="head">
          <h2 class="lead">Captures</h2>
          <HeadAction icon="manage" label="Manage" href="#/traces?tab=captures" />
        </div>
        <CaptureTable caps={data.captures} />
      </div>
    </div>
  );
}
