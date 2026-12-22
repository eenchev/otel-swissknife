// The recent batches of a destination, with the backend's answer to each.
import type { JSX } from "preact";

import { CloseButton, ErrorBanner, Loading, Pill } from "../components/ui";
import { ofIngestor } from "../lib/features";
import { api } from "../lib/api";
import { fmtBytes, fmtCount } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { BatchRecord } from "../lib/batchTypes";

// idList shows the first request ids of a batch.
export function idList(ids: number[], max = 5): string {
  const head = ids.slice(0, max).map((id) => "#" + String(id));
  return ids.length > max ? `${head.join(", ")} +${String(ids.length - max)}` : head.join(", ");
}

function Row({ b }: { b: BatchRecord }): JSX.Element {
  const r = b.result;
  return (
    <tr>
      <td class="mono">#{b.id}</td>
      <td>{b.signal}</td>
      <td class="num">{b.requests}</td>
      <td class="num">{b.items}</td>
      <td class="num">{fmtBytes(b.bytes)}</td>
      <td>
        <Pill state={r.state} />
      </td>
      <td class="small">
        {r.code && <code>{r.code}</code>} {r.latency_ms ? r.latency_ms.toFixed(1) + " ms" : ""}
        {r.attempts > 1 ? ` · ${String(r.attempts)} attempts` : ""}
        {r.rejected ? <div>{fmtCount(r.rejected, "item")} rejected</div> : null}
        {r.error && <div class="text-bad break-word">{r.error}</div>}
      </td>
      <td class="mono small">{idList(b.request_ids)}</td>
    </tr>
  );
}

export function DestBatches(props: { name: string; onClose: () => void }): JSX.Element {
  const [data, err] = usePoll(
    () =>
      api<{ batches: BatchRecord[] }>(
        ofIngestor(`/destinations/${encodeURIComponent(props.name)}/batches`),
      ),
    [props.name],
  );
  return (
    <div class="card flush">
      <div class="head">
        <h2>Recent batches of {props.name}</h2>
        <CloseButton onClick={props.onClose} />
      </div>
      <ErrorBanner text={err} />
      {!data && !err && <Loading />}
      {data?.batches.length === 0 && <div class="empty">No batch sent yet.</div>}
      {data && data.batches.length > 0 && (
        <table>
          <thead>
            <tr>
              <th>Batch</th>
              <th>Signal</th>
              <th class="num">Requests</th>
              <th class="num">Items</th>
              <th class="num">Size</th>
              <th>State</th>
              <th>Backend answer</th>
              <th>Requests in it</th>
            </tr>
          </thead>
          <tbody>
            {data.batches.map((b) => (
              <Row key={b.id} b={b} />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
