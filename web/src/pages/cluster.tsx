// Cluster: the instances and the archive partitions of a distributed setup,
// as Main reads them from the shared storage (docs/cluster.md). Main never
// calls the other processes: a late heartbeat makes an instance stale, and
// its state can be old.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { SnapshotNote } from "../components/snapshotNote";
import { Check, ErrorBanner, Loading, Pill, Seg } from "../components/ui";
import { PageTabs } from "../components/pageTabs";
import { api } from "../lib/api";
import type { ClusterSummary, Instance, InstancePage, PartitionList } from "../lib/clusterTypes";
import { ago, fmtBytes, fmtNum, fmtTime, orDash } from "../lib/format";
import { usePoll } from "../lib/hooks";
import { InstanceDetail } from "./clusterDetail";
import { ClusterHealth } from "./clusterHealth";
import { ClusterSettings } from "./clusterSettings";
import { ClusterTiles } from "./clusterTiles";
import { OwnSettings } from "./ownSettings";
import { ConfigFileCard } from "./settings";
import { PAGE_SIZE, type Refresh, healthState, instancesQuery } from "./clusterShared";
import { RefreshControl, refreshMs, useRefresh } from "./clusterRefresh";

/** The source of the events of a Kafka log (docs/kafka-log.md). */
const kafkaStream = "_kafka";

export { healthState, instancesQuery, stateNote } from "./clusterShared";

function Summary(props: { s: ClusterSummary; refresh: JSX.Element }): JSX.Element {
  const { s } = props;
  return (
    <div class="card stack">
      <div class="head">
        <h2>
          Cluster
          <Help doc="cluster.md">
            Each process publishes its status to the shared storage. Main reads it at most each 10
            seconds and never calls the other processes, so a faster refresh shows nothing new.
          </Help>
        </h2>
        {props.refresh}
      </div>
      <ClusterTiles s={s} />
      {(s.warnings ?? []).map((w) => (
        <ErrorBanner key={w} text={w} />
      ))}
      {(s.errors ?? []).map((e) => (
        <ErrorBanner key={e} text={e} />
      ))}
    </div>
  );
}

function InstanceTable(props: {
  list: Instance[];
  sel: string | undefined;
  onOpen: (key: string) => void;
}): JSX.Element {
  return (
    <table>
      <thead>
        <tr>
          <th>Health</th>
          <th>Role</th>
          <th>Instance</th>
          <th class="narrow-hide">Boot</th>
          <th class="narrow-hide">Version</th>
          <th>State</th>
          <th>Heartbeat</th>
        </tr>
      </thead>
      <tbody>
        {props.list.map((i) => {
          const key = i.instance_id + "/" + i.boot_id;
          return (
            <tr
              key={key}
              class={props.sel === key ? "clickable selected" : "clickable"}
              onClick={() => {
                props.onOpen(key);
              }}
            >
              <td>
                <Pill state={healthState(i.health)}>{i.health}</Pill>
              </td>
              <td>{i.role}</td>
              <td class="mono trunc" title={i.instance_id}>
                {i.instance_id}
              </td>
              <td class="mono small narrow-hide" title={i.boot_id}>
                {i.boot_id}
                {i.older_boot && <span class="hint"> (older)</span>}
              </td>
              <td class="small narrow-hide">{orDash(i.app_version)}</td>
              <td class="small" title={i.reason}>
                {i.state}
              </td>
              <td class="small hint">{ago(i.updated)}</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

function Filters(props: {
  role: string;
  health: string;
  current: boolean;
  onRole: (v: string) => void;
  onHealth: (v: string) => void;
  onCurrent: (v: boolean) => void;
}): JSX.Element {
  return (
    <div class="inline">
      <Seg
        label="Role"
        value={props.role}
        onChange={props.onRole}
        options={[
          ["", "All roles"],
          ["main", "Main"],
          ["ingestor", "Ingestors"],
          ["analyzer", "Analyzers"],
        ]}
      />
      <Seg
        label="Health"
        value={props.health}
        onChange={props.onHealth}
        options={[
          ["", "Any health"],
          ["up", "Up"],
          ["stale", "Stale", "warn"],
          ["offline", "Offline", "bad"],
        ]}
      />
      <Check checked={props.current} onChange={props.onCurrent}>
        Current boots only
      </Check>
    </div>
  );
}

// Pager moves through the pages of the server; one page is PAGE_SIZE.
function Pager(props: {
  total: number;
  offset: number;
  onOffset: (o: number) => void;
}): JSX.Element | null {
  const { total, offset } = props;
  if (total <= PAGE_SIZE) {
    return null;
  }
  return (
    <div class="inline small pager">
      <button
        disabled={offset === 0}
        onClick={() => {
          props.onOffset(Math.max(0, offset - PAGE_SIZE));
        }}
      >
        Previous
      </button>
      <span>
        {offset + 1}–{Math.min(offset + PAGE_SIZE, total)} of {total}
      </span>
      <button
        disabled={offset + PAGE_SIZE >= total}
        onClick={() => {
          props.onOffset(offset + PAGE_SIZE);
        }}
      >
        Next
      </button>
    </div>
  );
}

function Instances({ live, every }: Refresh): JSX.Element {
  const [role, setRole] = useState("");
  const [health, setHealth] = useState("");
  const [current, setCurrent] = useState(true);
  const [offset, setOffset] = useState(0);
  const [sel, setSel] = useState<string | undefined>();
  const [page, err] = usePoll(
    () => api<InstancePage>(instancesQuery(role, health, current, offset)),
    [role, health, current, offset],
    every,
    live,
  );
  const filter = (set: (v: string) => void) => (v: string) => {
    set(v);
    setOffset(0);
  };
  const list = page?.instances ?? [];
  const open = list.find((i) => i.instance_id + "/" + i.boot_id === sel);
  const card = (
    <div class="card flush">
      <div class="head">
        <Filters
          role={role}
          health={health}
          current={current}
          onRole={filter(setRole)}
          onHealth={filter(setHealth)}
          onCurrent={(v) => {
            setCurrent(v);
            setOffset(0);
          }}
        />
      </div>
      <ErrorBanner text={err} />
      {!page ? (
        !err && <Loading />
      ) : list.length === 0 ? (
        <div class="empty">No instances match.</div>
      ) : (
        <InstanceTable
          list={list}
          sel={sel}
          onOpen={(k) => {
            setSel(k === sel ? undefined : k);
          }}
        />
      )}
      {page && <Pager total={page.total} offset={offset} onOffset={setOffset} />}
    </div>
  );
  if (!open) {
    return card;
  }
  return (
    <div class="split">
      {card}
      <InstanceDetail
        key={sel}
        i={open}
        onClose={() => {
          setSel(undefined);
        }}
      />
    </div>
  );
}

function Partitions({ live, every }: Refresh): JSX.Element {
  const [rep, err] = usePoll(() => api<PartitionList>("/cluster/partitions"), [], every, live);
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  return (
    <div class="card flush">
      {(rep.errors ?? []).map((e) => (
        <ErrorBanner key={e} text={e} />
      ))}
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th title="Partition">#</th>
              <th class="narrow-hide">Lease</th>
              <th title="The analyzer that processes the partition">Analyzer</th>
              <th>Pending</th>
              <th title="The stream of each source ingestor">Streams</th>
            </tr>
          </thead>
          <tbody>
            {(rep.partitions ?? []).map((p) => (
              <tr key={p.partition}>
                <td>{p.partition}</td>
                <td class="narrow-hide">
                  <Pill state={p.leased ? "ok" : "warn"}>{p.leased ? "leased" : "free"}</Pill>
                </td>
                <td class="small">
                  {p.holder ? (
                    <>
                      <span class="mono">{p.holder}</span>
                      <div class="hint">
                        epoch {p.epoch} · {p.leased ? "until" : "expired"} {fmtTime(p.expires)}
                      </div>
                    </>
                  ) : (
                    "–"
                  )}
                </td>
                <td>{fmtNum(p.pending_events, 0)}</td>
                <td class="small">
                  {(p.streams ?? []).length === 0 ? (
                    <span class="hint">none</span>
                  ) : (
                    (p.streams ?? []).map((s) => (
                      <div key={s.ingestor_id + "." + s.boot_id}>
                        {s.ingestor_id === kafkaStream ? (
                          "Kafka topic"
                        ) : (
                          <span class="mono">{s.ingestor_id}</span>
                        )}{" "}
                        <span class="hint">
                          cp {s.checkpoint_seq} ·{" "}
                          {s.ingestor_id === kafkaStream
                            ? `${fmtNum(s.pending_events, 0)} records`
                            : `${fmtNum(s.pending_segments, 0)}${s.more ? "+" : ""} segments · ${fmtBytes(s.pending_bytes)}`}
                          {s.oldest_pending ? ` · oldest ${ago(s.oldest_pending)}` : ""}
                        </span>
                      </div>
                    ))
                  )}
                  {p.stream_count > (p.streams ?? []).length && (
                    <div class="hint">
                      and {fmtNum(p.stream_count - (p.streams ?? []).length, 0)} more with less
                      pending
                    </div>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

const TABS = [
  ["health", "Health", "#/cluster"],
  ["instances", "Instances", "#/cluster?tab=instances"],
  ["partitions", "Partitions", "#/cluster?tab=partitions"],
  ["telemetry", "Logs and metrics", "#/cluster?tab=telemetry"],
  ["settings", "Settings", "#/cluster?tab=settings"],
] as const;

export function Cluster(props: { live: boolean; tab?: string | null }): JSX.Element {
  const [choice, setChoice] = useRefresh();
  const [heartbeat, setHeartbeat] = useState(0);
  const every = refreshMs(choice, heartbeat);
  // Off stops only this page; the Live switch of the top bar stops all pages.
  const live = props.live && every > 0;
  const tab = TABS.find(([k]) => k === props.tab)?.[0] ?? "health";
  const [sum, err] = usePoll(() => api<ClusterSummary>("/cluster"), [], every, live);
  const beat = (sum?.status_interval_ns ?? 0) / 1e6;
  useEffect(() => {
    setHeartbeat(beat);
  }, [beat]);
  return (
    <div class="stack">
      {sum ? (
        <Summary
          s={sum}
          refresh={
            <RefreshControl
              every={every}
              heartbeat={heartbeat}
              paused={!props.live}
              read={sum.read}
              onChange={setChoice}
            />
          }
        />
      ) : (
        !err && <Loading />
      )}
      <ErrorBanner text={err && (sum ? `The refresh failed: ${err}` : err)} />
      <PageTabs label="Cluster" value={tab} tabs={[...TABS]} />
      {tab === "health" && <ClusterHealth live={live} every={every} sum={sum} />}
      {tab === "instances" && <Instances live={live} every={every} />}
      {tab === "partitions" && (
        <>
          <div class="card flush">
            <div class="head">
              <h2>
                Findings of the analyzers
                <Help doc="analyzer.md">
                  Insights on Main shows the findings that the analyzers committed for each
                  partition. A partition with a problem has old findings, or none.
                </Help>
              </h2>
            </div>
            <SnapshotNote live={live} every={every} />
          </div>
          <Partitions live={live} every={every} />
        </>
      )}
      {tab === "telemetry" && (
        <>
          <OwnSettings live={live} />
          {/* The file of Main has only settings of the Main process. */}
          <ConfigFileCard
            live={live}
            onReloaded={() => {
              location.reload();
            }}
          />
        </>
      )}
      {tab === "settings" && <ClusterSettings live={live} every={every} />}
    </div>
  );
}
