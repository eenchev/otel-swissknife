// The same data as OTel Arrow and as plain OTLP: the bytes side by side.
import type { JSX } from "preact";

import { Help } from "../components/popover";
import { ErrorBanner, HeadAction, Loading } from "../components/ui";
import { api } from "../lib/api";
import type { ArrowReport, ArrowSizeRow, ArrowStreams } from "../lib/arrowTypes";
import { fmtBytes, fmtNum } from "../lib/format";
import { useAttempt, usePoll } from "../lib/hooks";
import type { Signal } from "../lib/types";

// saved is the part of the OTLP zstd bytes that Arrow does not send. Arrow
// compresses its records with zstd, thus this is the fair comparison. When
// Arrow sends more bytes, the text says how much more.
export function saved(r: ArrowSizeRow): string {
  if (r.otlp_zstd_bytes === 0) {
    return "–";
  }
  const pct = (100 * (r.otlp_zstd_bytes - r.arrow_bytes)) / r.otlp_zstd_bytes;
  return pct >= 0 ? pct.toFixed(1) + "%" : `${(-pct).toFixed(1)}% more`;
}

// larger is true when Arrow sends more bytes than OTLP zstd.
export function larger(r: ArrowSizeRow): boolean {
  return r.otlp_zstd_bytes > 0 && r.arrow_bytes > r.otlp_zstd_bytes;
}

// streamsText tells the open and the refused streams of the receiver.
export function streamsText(s: ArrowStreams): string {
  const limit = s.max > 0 ? ` of at most ${String(s.max)}` : " (no limit)";
  const refused =
    s.refused > 0 ? ` · ${fmtNum(s.refused)} refused because the limit was reached` : "";
  return `Receiver streams: ${String(s.open)} open${limit}${refused}.`;
}

function ratio(v: number): string {
  return v > 0 ? v.toFixed(2) + "×" : "–";
}

function Row({ r }: { r: ArrowSizeRow }): JSX.Element {
  // The bar is the Arrow bytes as a part of the larger of the two sizes.
  const max = Math.max(r.otlp_bytes, r.arrow_bytes);
  const width = max > 0 ? (100 * r.arrow_bytes) / max : 0;
  return (
    <tr>
      <td>{r.side === "receiver" ? "Arrow receiver" : "destination"}</td>
      <td class="mono trunc">{r.name || "–"}</td>
      <td class="num narrow-hide">{fmtNum(r.batches)}</td>
      <td class="num narrow-hide">{fmtBytes(r.otlp_bytes)}</td>
      <td class="num narrow-hide">{fmtBytes(r.otlp_zstd_bytes)}</td>
      <td class="bar-cell num" title="Arrow bytes as a part of the larger size">
        <div class="bar" style={{ width: String(width) + "%" }} />
        <span>{fmtBytes(r.arrow_bytes)}</span>
      </td>
      <td class="num narrow-hide">{ratio(r.ratio)}</td>
      <td class="num narrow-hide">{ratio(r.ratio_zstd)}</td>
      <td class={larger(r) ? "num warn-text" : "num"}>{saved(r)}</td>
    </tr>
  );
}

export function ArrowSizes(props: { signal: Signal; live: boolean }): JSX.Element {
  const { signal, live } = props;
  const [rep, err, reload] = usePoll(
    () => api<ArrowReport>(`/arrow?signal=${signal}`),
    [signal],
    3000,
    live,
  );
  const [clearErr, attempt] = useAttempt();
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const clear = async (): Promise<void> => {
    await api("/arrow", { method: "DELETE" });
    reload();
  };
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          OTel Arrow · Arrow bytes and OTLP bytes of the same data
          <Help doc="arrow.md">
            Sizes before gRPC compression. The Arrow library compresses its records with zstd, so
            compare Arrow with OTLP zstd: that is the fair ratio, and Saved uses it. The first
            batches of a stream also carry the Arrow schemas and dictionaries, so the ratio grows on
            long streams.
          </Help>
        </h2>
        <HeadAction
          icon="clear"
          label="Clear"
          onClick={() => {
            attempt(clear);
          }}
        />
      </div>
      <ErrorBanner text={clearErr} />
      {rep.rows.length === 0 ? (
        <div class="empty">
          No Arrow data yet. Set receivers.arrow.listen, or add a destination with type: arrow.
        </div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Side</th>
              <th>Name</th>
              <th class="num narrow-hide">Batches</th>
              <th class="num narrow-hide">OTLP bytes</th>
              <th class="num narrow-hide">OTLP zstd</th>
              <th class="num">Arrow bytes</th>
              <th class="num narrow-hide">OTLP / Arrow</th>
              <th class="num narrow-hide">zstd / Arrow</th>
              <th class="num" title="Saved against OTLP zstd">
                Saved
              </th>
            </tr>
          </thead>
          <tbody>
            {rep.rows.map((r) => (
              <Row key={r.side + r.name} r={r} />
            ))}
          </tbody>
        </table>
      )}
      <div class="hint pad-top">
        {rep.rows.some(larger) &&
          "Arrow is larger than OTLP zstd here. Small batches and short streams send the Arrow schemas and dictionaries again and again: send larger batches over long streams. "}
        {streamsText(rep.streams)}
      </div>
    </div>
  );
}
