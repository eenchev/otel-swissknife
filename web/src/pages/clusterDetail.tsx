// The detail of one instance boot on the Cluster page: its status and the
// details of its role.
import type { JSX } from "preact";

import { DetailPane } from "../components/detailPane";
import { ErrorBanner, Pill } from "../components/ui";
import type { AnalyzerDetails, IngestorDetails, Instance, MainDetails } from "../lib/clusterTypes";
import { fmtBytes, fmtNum, fmtTime, orDash } from "../lib/format";
import { healthState, stateNote } from "./clusterShared";

function IngestorPart({ d }: { d: IngestorDetails }): JSX.Element {
  const protocols = Object.entries(d.protocols ?? {});
  return (
    <>
      {d.commands_disabled && (
        <div class="hint">Runs no commands from Main (shared_storage.disable_commands).</div>
      )}
      <div class="section-title">Receivers</div>
      <div class="kv">
        {(d.receivers ?? []).map((r) => [
          <span key={r.kind}>{r.kind}</span>,
          <span key={r.kind + "="}>
            {r.running ? orDash(r.address) : "not running"}
            {r.tls ? " · TLS" : ""}
          </span>,
        ])}
      </div>
      <div class="section-title">Events by protocol</div>
      {protocols.length === 0 ? (
        <div class="hint">No events yet.</div>
      ) : (
        <div class="kv">
          {protocols.map(([p, c]) => [
            <span key={p}>{p}</span>,
            <span key={p + "="}>
              {fmtNum(c.accepted, 0)} accepted · {fmtNum(c.failed, 0)} failed
            </span>,
          ])}
        </div>
      )}
      <div class="section-title">Destinations</div>
      <div class="kv">
        {(d.destinations ?? []).map((x) => [
          <span key={x.name}>
            {x.name}
            {x.primary ? " (primary)" : ""}
          </span>,
          <span key={x.name + "="}>
            {x.health} · {fmtNum(x.sent_requests, 0)} sent · {fmtNum(x.failed_requests, 0)} failed ·
            queue {x.queue_depth}
          </span>,
        ])}
      </div>
      <div class="section-title">Archive writes</div>
      <div class="kv">
        <span>Events</span>
        <span>{fmtNum(d.writer.events, 0)}</span>
        <span>Segments</span>
        <span>
          {fmtNum(d.writer.segments, 0)} ({fmtBytes(d.writer.bytes)})
        </span>
        <span>Failed events</span>
        <span>{fmtNum(d.writer.failed_events, 0)}</span>
        <span>Retries · backpressure</span>
        <span>
          {fmtNum(d.writer.retries, 0)} · {fmtNum(d.writer.backpressure, 0)}
        </span>
        <span>Pending</span>
        <span>{fmtBytes(d.writer.pending_bytes)}</span>
      </div>
    </>
  );
}

function MainPart({ d }: { d: MainDetails }): JSX.Element {
  return (
    <>
      <div class="section-title">Capture catalog</div>
      <div class="kv">
        <span>Captures</span>
        <span>{d.captures}</span>
        <span>Revision</span>
        <span>{d.definitions_revision}</span>
      </div>
    </>
  );
}

// BadEvents lists the last events that the analyzer skipped.
function BadEvents({ d }: { d: AnalyzerDetails }): JSX.Element | null {
  const bad = d.recent_bad ?? [];
  if (bad.length === 0) return null;
  return (
    <>
      <div class="section-title">Last bad events ({bad.length})</div>
      <div class="kv">
        {bad.map((b) => [
          <span key={b.event_id}>{fmtTime(b.skipped)}</span>,
          <span key={b.event_id + "="}>
            {b.signal} · {b.protocol} · from {b.ingestor_id} · {b.event_id}: {b.error}
          </span>,
        ])}
      </div>
    </>
  );
}

function AnalyzerPart({ d }: { d: AnalyzerDetails }): JSX.Element {
  const leases = d.leases ?? [];
  return (
    <>
      <div class="section-title">Processing</div>
      <div class="kv">
        <span>Events</span>
        <span>
          {fmtNum(d.events, 0)} · {fmtNum(d.duplicates, 0)} duplicates · {fmtNum(d.bad_events, 0)}{" "}
          bad
        </span>
        <span>Segments</span>
        <span>
          {fmtNum(d.segments, 0)} · {fmtNum(d.compacted_segments, 0)} compacted ·{" "}
          {fmtNum(d.expired_segments, 0)} expired
        </span>
        <span>Errors · lost leases</span>
        <span>
          {fmtNum(d.errors, 0)} · {fmtNum(d.leases_lost, 0)}
        </span>
        <span>Findings</span>
        <span>
          {fmtNum(d.findings_commits, 0)} commits · {fmtNum(d.duplicate_window_resets, 0)} window
          resets · {fmtNum(d.replayed_segments, 0)} replayed segments · {fmtNum(d.findings_lost, 0)}{" "}
          lost
        </span>
        <span>Lag</span>
        <span>{d.lag_seconds} s</span>
        <span>Captures</span>
        <span>
          {d.captures} · catalog revision {d.definitions_revision}
        </span>
      </div>
      {d.definitions_error && <ErrorBanner text={`Capture catalog: ${d.definitions_error}`} />}
      <BadEvents d={d} />
      <div class="section-title">Leases ({leases.length})</div>
      {leases.length === 0 ? (
        <div class="hint">No leases.</div>
      ) : (
        <div class="kv">
          {leases.map((l) => [
            <span key={l.partition}>partition {l.partition}</span>,
            <span key={String(l.partition) + "="}>
              epoch {l.epoch} · until {fmtTime(l.expires)}
            </span>,
          ])}
        </div>
      )}
    </>
  );
}

export function InstanceDetail(props: { i: Instance; onClose: () => void }): JSX.Element {
  const { i } = props;
  const note = stateNote(i);
  const groups = Object.entries(i.self_metrics ?? {})
    .filter(([, on]) => on)
    .map(([g]) => g);
  return (
    <DetailPane open onClose={props.onClose} label="Instance detail">
      <div class="head">
        <h2>
          {i.role} {i.instance_id}
        </h2>
        <Pill state={healthState(i.health)}>{i.health}</Pill>
      </div>
      {note && <div class="hint">{note}</div>}
      {i.partial && <ErrorBanner text={i.partial} />}
      <div class="kv">
        <span>Boot</span>
        <span class="mono">{i.boot_id}</span>
        <span>State</span>
        <span>
          {i.state}
          {i.reason ? ` (${i.reason})` : ""}
        </span>
        <span>Version</span>
        <span>
          {orDash(i.app_version)} {i.revision ?? ""}
        </span>
        <span>Started</span>
        <span>{fmtTime(i.started)}</span>
        <span>Heartbeat</span>
        <span>
          {fmtTime(i.updated)} (every {Math.round(i.interval_ns / 1e9)} s)
        </span>
        <span>Self-metrics</span>
        <span class="break-normal">{groups.join(", ") || "–"}</span>
      </div>
      {i.details?.ingestor && <IngestorPart d={i.details.ingestor} />}
      {i.details?.analyzer && <AnalyzerPart d={i.details.analyzer} />}
      {i.details?.main && <MainPart d={i.details.main} />}
    </DetailPane>
  );
}
