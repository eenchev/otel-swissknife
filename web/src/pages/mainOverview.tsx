// The Overview of Main (the main role): the overview of a standalone
// process with the sums of all ingestors, and the distributed setup as the status snapshots tell it
// (docs/cluster.md): the processes, the ingestion and the processing rates,
// the backlog and the captures that the analyzers fill.
import type { JSX } from "preact";
import { useRef } from "preact/hooks";

import { CaptureTable } from "../components/tables";
import { ErrorBanner, HeadAction, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import type { ClusterSummary, Instance, InstancePage } from "../lib/clusterTypes";
import { fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { CaptureInfo } from "../lib/types";
import { ClusterTiles } from "./clusterTiles";
import { PipelineMap } from "./pipelineMap";
import { STATUS_POLL, healthState } from "./clusterShared";

interface Sample {
  t: number; // the heartbeat time, ms
  n: number; // the event counter
}

/** rateOf is the events per second between two samples; null without a step. */
export function rateOf(prev: Sample | undefined, cur: Sample): number | null {
  if (!prev || cur.t <= prev.t || cur.n < prev.n) {
    return null;
  }
  return ((cur.n - prev.n) * 1000) / (cur.t - prev.t);
}

// eventsOf is the counter of a process: the events that an ingestor wrote
// or that an analyzer handled.
function eventsOf(i: Instance): number {
  return i.details?.ingestor?.writer.events ?? i.details?.analyzer?.events ?? 0;
}

/**
 * useRates keeps the last two heartbeats of each process and gives its
 * events per second. A process keeps its last rate until its next
 * heartbeat.
 */
function useRates(list: Instance[]): Map<string, number | null> {
  const seen = useRef(new Map<string, { last: Sample; rate: number | null }>());
  const out = new Map<string, number | null>();
  for (const i of list) {
    const key = i.instance_id + "/" + i.boot_id;
    const cur = { t: Date.parse(i.updated), n: eventsOf(i) };
    const s = seen.current.get(key);
    if (s?.last.t !== cur.t) {
      seen.current.set(key, { last: cur, rate: rateOf(s?.last, cur) ?? s?.rate ?? null });
    }
    out.set(key, seen.current.get(key)?.rate ?? null);
  }
  return out;
}

const keyOf = (i: Instance): string => i.instance_id + "/" + i.boot_id;

function HealthCell({ i }: { i: Instance }): JSX.Element {
  return (
    <td>
      <Pill state={healthState(i.health)}>{i.health}</Pill>
    </td>
  );
}

function Ingestors(props: { list: Instance[]; rates: Map<string, number | null> }): JSX.Element {
  return (
    <div class="card flush grow-wide">
      <div class="head">
        <h2 class="lead">Ingestors</h2>
      </div>
      {props.list.length === 0 ? (
        <div class="empty">No ingestor is running.</div>
      ) : (
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Instance</th>
                <th>Health</th>
                <th class="num">Events/s</th>
                <th class="num">Failed</th>
                <th class="num narrow-hide">Pending</th>
                <th>Destinations</th>
              </tr>
            </thead>
            <tbody>
              {props.list.map((i) => {
                const d = i.details?.ingestor;
                const dests = d?.destinations ?? [];
                const down = dests.filter((x) => x.health === "failing");
                return (
                  <tr key={keyOf(i)}>
                    <td class="mono trunc">{i.instance_id}</td>
                    <HealthCell i={i} />
                    <td class="num">{fmtNum(props.rates.get(keyOf(i)))}</td>
                    <td class={d?.writer.failed_events ? "num text-bad" : "num"}>
                      {fmtNum(d?.writer.failed_events ?? 0, 0)}
                    </td>
                    <td class="num narrow-hide">{fmtBytes(d?.writer.pending_bytes ?? 0)}</td>
                    <td class="small">
                      {dests.length === 0
                        ? "–"
                        : down.length === 0
                          ? `${String(dests.length)} ok`
                          : down.map((x) => `${x.name}: ${x.health}`).join(", ")}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function Analyzers(props: { list: Instance[]; rates: Map<string, number | null> }): JSX.Element {
  return (
    <div class="card flush grow-wide">
      <div class="head">
        <h2 class="lead">Analyzers</h2>
      </div>
      {props.list.length === 0 ? (
        <div class="empty">No analyzer is running: the archive is not processed.</div>
      ) : (
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Instance</th>
                <th>Health</th>
                <th class="num">Events/s</th>
                <th class="num">Lag</th>
                <th class="num">Bad</th>
                <th class="num narrow-hide">Errors</th>
                <th class="num narrow-hide">Partitions</th>
              </tr>
            </thead>
            <tbody>
              {props.list.map((i) => {
                const d = i.details?.analyzer;
                return (
                  <tr key={keyOf(i)}>
                    <td class="mono trunc">{i.instance_id}</td>
                    <HealthCell i={i} />
                    <td class="num">{fmtNum(props.rates.get(keyOf(i)))}</td>
                    <td class="num">{d ? `${String(d.lag_seconds)} s` : "–"}</td>
                    <td class={d?.bad_events ? "num text-bad" : "num"}>
                      {fmtNum(d?.bad_events ?? 0, 0)}
                    </td>
                    <td class={d?.errors ? "num narrow-hide text-bad" : "num narrow-hide"}>
                      {fmtNum(d?.errors ?? 0, 0)}
                    </td>
                    <td class="num narrow-hide">{d?.leases?.length ?? 0}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

export function MainOverview(props: {
  live: boolean;
  captures: CaptureInfo[];
  signals: JSX.Element;
  pipeline: JSX.Element;
}): JSX.Element {
  const { live } = props;
  const [sum, err] = usePoll(() => api<ClusterSummary>("/cluster"), [], STATUS_POLL, live);
  const [page] = usePoll(
    () => api<InstancePage>("/cluster/instances?current=true&limit=500"),
    [],
    STATUS_POLL,
    live,
  );
  const list = page?.instances ?? [];
  const rates = useRates(list);
  const running = (role: string): Instance[] =>
    list.filter((i) => i.role === role && i.health !== "offline");
  return (
    <div class="stack">
      <div class="card stack">
        <div class="head">
          <h2 class="lead">Distributed setup</h2>
          <HeadAction icon="expand" label="Cluster" href="#/cluster" />
        </div>
        {sum ? <ClusterTiles s={sum} /> : err ? <ErrorBanner text={err} /> : <Loading />}
      </div>
      <div class="row">
        <Ingestors list={running("ingestor")} rates={rates} />
        <Analyzers list={running("analyzer")} rates={rates} />
      </div>
      {props.signals}
      <PipelineMap live={props.live} />
      {props.pipeline}
      <div class="card flush">
        <div class="head">
          <h2 class="lead">Captures</h2>
          <HeadAction icon="manage" label="Manage" href="#/traces?tab=captures" />
        </div>
        {props.captures.length === 0 ? (
          <div class="empty">
            No capture filter yet. Make one on the Items page of a signal: the analyzers capture the
            items that match it.
          </div>
        ) : (
          <CaptureTable caps={props.captures} />
        )}
      </div>
    </div>
  );
}
