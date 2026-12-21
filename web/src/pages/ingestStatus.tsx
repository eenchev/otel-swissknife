// The distributed ingestion status: the role, what the ingestor published
// to the internal Kafka and what the worker consumed and archived.
import type { JSX } from "preact";

import { Help } from "../components/popover";
import { Banner, ErrorBanner, Pill } from "../components/ui";
import { api } from "../lib/api";
import { fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { IngestStatus } from "../lib/ingestTypes";

function Count(props: { label: string; value: number; warn?: boolean }): JSX.Element {
  return (
    <>
      <span>{props.label}</span>
      <span class={props.warn && props.value > 0 ? "warn-text" : undefined}>
        {fmtNum(props.value)}
      </span>
    </>
  );
}

function Ingestor({ s }: { s: IngestStatus }): JSX.Element {
  const rows = Object.entries(s.by_protocol ?? {}).sort(([a], [b]) => a.localeCompare(b));
  return (
    <>
      <div class="kv mt-3">
        <Count label="published events" value={s.published} />
        <span>published bytes</span>
        <span>{fmtBytes(s.published_bytes)}</span>
        <Count label="publish failures" value={s.publish_failed} warn />
        <Count label="too large" value={s.too_large} warn />
        <Count label="offloaded payloads" value={s.offloaded_payloads} />
        <Count label="Kafka source commits" value={s.source_commits} />
      </div>
      {rows.length > 0 && (
        <table class="mt-3">
          <thead>
            <tr>
              <th>protocol</th>
              <th class="num">published</th>
              <th class="num">failed</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(([p, c]) => (
              <tr key={p}>
                <td class="mono">{p}</td>
                <td class="num">{fmtNum(c.published)}</td>
                <td class={c.failed > 0 ? "num warn-text" : "num"}>{fmtNum(c.failed)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  );
}

function Worker({ s }: { s: IngestStatus }): JSX.Element {
  return (
    <div class="kv mt-3">
      <Count label="consumed events" value={s.consumed} />
      <Count label="duplicates" value={s.duplicates} />
      <Count label="invalid" value={s.invalid} warn />
      <Count label="handle failures" value={s.handle_failed} warn />
      <Count label="archived objects" value={s.archived_objects} />
      <span>archived bytes</span>
      <span>{fmtBytes(s.archived_bytes)}</span>
      <Count label="archive failures" value={s.archive_failed} warn />
      <Count label="commits" value={s.commits} />
      <Count label="commit failures" value={s.commit_failed} warn />
    </div>
  );
}

// weakText names the internal topics that do not exist or lose events if
// one broker fails.
export function weakText(s: IngestStatus): string {
  const weak = (s.topics ?? []).filter((t) => t.weak);
  const missing = weak.filter((t) => t.replication_factor === 0).map((t) => t.topic);
  const low = weak
    .filter((t) => t.replication_factor > 0)
    .map(
      (t) =>
        `${t.topic} (RF ${String(t.replication_factor)}, min ISR ${String(t.min_insync_replicas)})`,
    );
  const parts = [];
  if (missing.length > 0) {
    parts.push(`Missing internal topics: ${missing.join(", ")}. Create them before you send data.`);
  }
  if (low.length > 0) {
    parts.push(
      `Weak internal topics: ${low.join(", ")}. Use RF 3 or more and min.insync.replicas 2 or more.`,
    );
  }
  return parts.join(" ");
}

// IngestStatusCard shows nothing in standalone mode.
export function IngestStatusCard({ live }: { live: boolean }): JSX.Element | null {
  const [s, err] = usePoll(() => api<IngestStatus>("/ingest"), [], 5000, live);
  if (!s || s.role === "standalone") {
    return err ? <ErrorBanner text={err} /> : null;
  }
  const weak = weakText(s);
  return (
    <div class="card">
      <div class="head">
        <h2>
          Distributed ingestion <Pill state="ok">{s.role}</Pill>
          <Help doc="ingest.md">
            The ingestor publishes each request to the internal Kafka before it answers. The worker
            reads the internal topics, archives the events and captures them.
          </Help>
        </h2>
      </div>
      <ErrorBanner text={err} />
      {weak && <Banner>{weak}</Banner>}
      {s.last_error && <Banner error>{`Last error: ${s.last_error}`}</Banner>}
      {s.role === "worker" ? <Worker s={s} /> : <Ingestor s={s} />}
    </div>
  );
}
