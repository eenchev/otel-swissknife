// The Health tab of the Cluster page (docs/cluster.md): the diagram of the
// processes, how the ingestors write and how the analyzers keep up, as the status snapshots tell it.
import type { JSX } from "preact";
import { useRef, useState } from "preact/hooks";

import { ErrorBanner, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { keyOf } from "../lib/clusterNodes";
import type { ClusterSummary, Instance, InstancePage } from "../lib/clusterTypes";
import { fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import { InstanceDetail } from "./clusterDetail";
import { ClusterDiagram } from "./clusterDiagram";
import { type Refresh, healthState } from "./clusterShared";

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
 * startSample is the counter at the start of the process. The first rate is
 * the average since then, so the table has a number before the second heartbeat.
 */
function startSample(i: Instance): Sample {
  return { t: Date.parse(i.started), n: 0 };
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
    const key = keyOf(i);
    const cur = { t: Date.parse(i.updated), n: eventsOf(i) };
    const s = seen.current.get(key);
    if (s?.last.t !== cur.t) {
      seen.current.set(key, {
        last: cur,
        rate: rateOf(s?.last ?? startSample(i), cur) ?? s?.rate ?? null,
      });
    }
    out.set(key, seen.current.get(key)?.rate ?? null);
  }
  return out;
}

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
                <th
                  class="num"
                  title="Since the last heartbeat; at first, the average since the start"
                >
                  Events/s
                </th>
                <th class="num">Failed</th>
                <th class="num narrow-hide">Pending</th>
              </tr>
            </thead>
            <tbody>
              {props.list.map((i) => {
                const d = i.details?.ingestor;
                return (
                  <tr key={keyOf(i)}>
                    <td class="mono trunc">{i.instance_id}</td>
                    <HealthCell i={i} />
                    <td class="num">{fmtNum(props.rates.get(keyOf(i)))}</td>
                    <td class={d?.writer.failed_events ? "num text-bad" : "num"}>
                      {fmtNum(d?.writer.failed_events ?? 0, 0)}
                    </td>
                    <td class="num narrow-hide">{fmtBytes(d?.writer.pending_bytes ?? 0)}</td>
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
                <th
                  class="num"
                  title="Since the last heartbeat; at first, the average since the start"
                >
                  Events/s
                </th>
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

export function ClusterHealth(props: Refresh & { sum: ClusterSummary | null }): JSX.Element {
  const { live, every } = props;
  const [sel, setSel] = useState<string | undefined>();
  const [page, err] = usePoll(
    () => api<InstancePage>("/cluster/instances?current=true&limit=500"),
    [],
    every,
    live,
  );
  const list = page?.instances ?? [];
  const rates = useRates(list);
  if (!page) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const running = (role: string): Instance[] =>
    list.filter((i) => i.role === role && i.health !== "offline");
  const open = list.find((i) => keyOf(i) === sel);
  const diagram = (
    <ClusterDiagram
      sum={props.sum}
      list={list}
      rates={rates}
      selected={open && sel}
      onSelect={(k) => {
        setSel(k === sel ? undefined : k);
      }}
    />
  );
  return (
    <>
      {/* The diagram stays in one place of the tree, so it keeps its zoom and its boxes. */}
      <div class={open && "split"}>
        {diagram}
        {open && (
          <InstanceDetail
            key={sel}
            i={open}
            onClose={() => {
              setSel(undefined);
            }}
          />
        )}
      </div>
      <div class="row">
        <Ingestors list={running("ingestor")} rates={rates} />
        <Analyzers list={running("analyzer")} rates={rates} />
      </div>
    </>
  );
}
