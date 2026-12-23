// The Health page of a standalone process: only the state of the process
// itself. The OTLP data has its own pages. On Main, the Cluster page is the
// page for this.
import type { ComponentChildren, JSX } from "preact";

import { Help } from "../components/popover";
import { Banner, ErrorBanner, Loading } from "../components/ui";
import { PageTabs } from "../components/pageTabs";
import { api } from "../lib/api";
import { duration, fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { ProcessHealth, StorageInfo } from "../lib/selfHealth";
import { Revision } from "./clusterPublish";
import { OwnSettings } from "./ownSettings";

function Tile(p: {
  label: string;
  value: string;
  sub: ComponentChildren;
  bad?: boolean;
}): JSX.Element {
  return (
    <div class="tile">
      <div class="label">{p.label}</div>
      <div class="value">{p.value}</div>
      <div class={p.bad ? "sub text-bad" : "sub"}>{p.sub}</div>
    </div>
  );
}

export function ProcessCard({ h }: { h: ProcessHealth }): JSX.Element {
  const q = h.inspection;
  const memory = h.resident_bytes
    ? `heap ${fmtBytes(h.heap_bytes)}`
    : `${fmtNum(h.goroutines, 0)} goroutines`;
  return (
    <div class="card stack">
      <div class="head">
        <h2>
          Process
          <Help doc="health.md">
            The state of this SwissKnife process. The state of the OTLP data is on the other pages.
          </Help>
        </h2>
      </div>
      <div class="tiles">
        <Tile
          label="State"
          value={h.ready ? "Ready" : "Not ready"}
          sub={h.reason ?? "accepts data"}
          bad={!h.ready}
        />
        <Tile
          label="Uptime"
          value={duration(h.started)}
          sub={"since " + new Date(h.started).toLocaleString([], { hour12: false })}
        />
        <Tile label="Memory" value={fmtBytes(h.resident_bytes ?? h.heap_bytes)} sub={memory} />
        <Tile
          label="Not inspected"
          value={fmtNum(q.dropped, 0)}
          sub={`requests · queue ${fmtNum(q.queue_depth, 0)}/${fmtNum(q.queue_capacity, 0)}`}
          bad={q.dropped > 0}
        />
        <Tile
          label="Version"
          value={h.version}
          sub={h.revision ? <Revision rev={h.revision} /> : "no revision"}
        />
      </div>
      {q.dropped > 0 && (
        <Banner>
          {fmtNum(q.dropped, 0)} requests were forwarded but not inspected because the inspection
          queue was full. They are not in the statistics, the captures or the insights.
        </Banner>
      )}
    </div>
  );
}

export function StorageCard({ s }: { s: StorageInfo }): JSX.Element {
  const caps = s.captures ?? [];
  const sum = (get: (c: (typeof caps)[number]) => number): number =>
    caps.reduce((n, c) => n + get(c), 0);
  const hist = s.history;
  const errors = [...caps.map((c) => c.error && `${c.id}: ${c.error}`), hist?.error].filter(
    (e): e is string => !!e,
  );
  return (
    <div class="card stack">
      <div class="head">
        <h2>
          Storage
          <Help doc="storage.md">
            Where this process keeps the items of the persisted captures and the stats history.
          </Help>
        </h2>
      </div>
      {errors.map((e) => (
        <ErrorBanner key={e} text={e} />
      ))}
      <div class="kv">
        <span>Capture store</span>
        <span class="prose">
          {s.type === "memory" ? "memory only: a restart clears the captures" : s.type}
          {s.encrypted ? " · encrypted" : ""}
        </span>
        {s.type !== "memory" && (
          <>
            <span>Stored items</span>
            <span class="prose">
              {fmtNum(sum((c) => c.items))} in {caps.length} captures ·{" "}
              {fmtBytes(sum((c) => c.bytes))}
            </span>
          </>
        )}
        <span>Stats history</span>
        <span class="prose">
          {hist ? (
            <>
              {fmtBytes((hist.levels ?? []).reduce((n, l) => n + l.bytes, 0))} ·{" "}
              {fmtNum(hist.writes, 0)} writes ·{" "}
              <span class={hist.failed ? "text-bad" : undefined}>
                {fmtNum(hist.failed, 0)} failed
              </span>
            </>
          ) : (
            "off"
          )}
        </span>
      </div>
    </div>
  );
}

function Status({ live }: { live: boolean }): JSX.Element {
  const [h, err] = usePoll(() => api<ProcessHealth>("/health"), [], 5000, live);
  // The storage counts can read many files.
  const [s, storeErr] = usePoll(() => api<StorageInfo>("/storage"), [], 30000, live);
  return (
    <>
      <ErrorBanner text={err} />
      {h ? <ProcessCard h={h} /> : !err && <Loading />}
      <ErrorBanner text={storeErr} />
      {s && <StorageCard s={s} />}
    </>
  );
}

export function Health(props: { live: boolean; tab: string | null }): JSX.Element {
  const tab = props.tab === "telemetry" ? "telemetry" : "status";
  return (
    <div class="stack">
      <PageTabs
        label="Health"
        value={tab}
        tabs={[
          ["status", "Status", "#/health"],
          ["telemetry", "Logs and metrics", "#/health?tab=telemetry"],
        ]}
      />
      {tab === "status" ? <Status live={props.live} /> : <OwnSettings live={props.live} />}
    </div>
  );
}
