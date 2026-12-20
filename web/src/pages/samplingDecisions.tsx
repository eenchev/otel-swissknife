// The tail-sampling decisions of a simulation: which captured traces the
// Collector tail_sampling policies keep, per policy and per trace.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Pill, Seg, scrollRegion } from "../components/ui";
import { fmtNum } from "../lib/format";
import type { SamplingReport } from "../lib/samplingTypes";
import { traceHref } from "./trace";

type Only = "" | "sampled" | "not_sampled";
const ONLY: readonly (readonly [Only, string])[] = [
  ["", "All"],
  ["sampled", "Kept"],
  ["not_sampled", "Not kept"],
];

const DECISION_STATE: Record<string, string> = {
  sampled: "ok",
  inverted_sampled: "ok",
  not_sampled: "disabled",
  inverted_not_sampled: "error",
  dropped: "error",
  skipped: "warn",
};

function pct(n: number, of: number): string {
  return of === 0 ? "–" : `${((100 * n) / of).toFixed(1)}%`;
}

function Summary({ rep }: { rep: SamplingReport }): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          Tail sampling: kept {fmtNum(rep.sampled_traces)} of {fmtNum(rep.traces)} traces (
          {pct(rep.sampled_traces, rep.traces)}) · {fmtNum(rep.sampled_spans)} of{" "}
          {fmtNum(rep.spans)} spans ({pct(rep.sampled_spans, rep.spans)})
        </h2>
      </div>
      {rep.warnings.map((w) => (
        <div class="banner" key={w}>
          {w}
        </div>
      ))}
      <div class="table-wrap" {...scrollRegion("Policy decisions")}>
        <table>
          <thead>
            <tr>
              <th>Policy</th>
              <th>Type</th>
              <th>Decisions</th>
            </tr>
          </thead>
          <tbody>
            {rep.policies.map((p) => (
              <tr key={p.name}>
                <td class="mono">{p.name}</td>
                <td class="small">{p.type}</td>
                <td class="small">
                  {Object.entries(p.decisions).map(([d, n]) => (
                    <span key={d} style={{ marginRight: "6px" }}>
                      <Pill state={DECISION_STATE[d] ?? "warn"}>
                        {d.replaceAll("_", " ")} {fmtNum(n)}
                      </Pill>
                    </span>
                  ))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function Traces({ rep, only }: { rep: SamplingReport; only: Only }): JSX.Element {
  const items = rep.items.filter(
    (t) => only === "" || (only === "sampled" ? t.sampled : !t.sampled),
  );
  if (items.length === 0) {
    return <div class="empty">No traces.</div>;
  }
  return (
    <div class="card flush">
      <div class="table-wrap" {...scrollRegion("Sampled traces")}>
        <table>
          <thead>
            <tr>
              <th>Result</th>
              <th>Trace</th>
              <th>Service</th>
              <th class="num">Spans</th>
              <th class="num">Duration</th>
              <th>Policies</th>
            </tr>
          </thead>
          <tbody>
            {items.map((t) => (
              <tr key={t.trace_id}>
                <td>
                  <Pill state={t.sampled ? "ok" : "disabled"}>
                    {t.sampled ? "kept" : "not kept"}
                  </Pill>
                </td>
                <td class="mono trunc">
                  <a href={traceHref(t.trace_id)}>{t.root || t.trace_id}</a>
                  {t.partial && <div class="hint">no root span in the capture</div>}
                </td>
                <td class="small">{t.service || "–"}</td>
                <td class="num">{fmtNum(t.spans)}</td>
                <td class="num">{fmtNum(t.duration_ms)} ms</td>
                <td class="small">
                  {t.decisions.map((d, i) => (
                    <span key={i} style={{ marginRight: "6px" }} title={rep.policies[i]?.name}>
                      <Pill state={DECISION_STATE[d] ?? "warn"}>{rep.policies[i]?.name}</Pill>
                    </span>
                  ))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

export function SamplingDecisions({ rep }: { rep: SamplingReport }): JSX.Element {
  const [only, setOnly] = useState<Only>("");
  return (
    <>
      <Summary rep={rep} />
      <div class="inline">
        <Seg options={ONLY} value={only} onChange={setOnly} label="Show" />
      </div>
      <Traces rep={rep} only={only} />
    </>
  );
}
