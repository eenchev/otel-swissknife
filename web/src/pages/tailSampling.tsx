// Tail-sampling simulator: runs Collector tail_sampling policies on the
// captured traces and shows which traces the Collector would keep.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { LintEditor } from "../components/lintEditor";
import { Pill, Seg } from "../components/ui";
import { api } from "../lib/api";
import { fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { SamplingReport } from "../lib/samplingTypes";
import type { CaptureInfo } from "../lib/types";
import { ForwardSampling } from "./forwardSampling";
import { traceHref } from "./trace";

export const EXAMPLE = `policies:
  - name: errors
    type: status_code
    status_code: {status_codes: [ERROR]}
  - name: slow
    type: latency
    latency: {threshold_ms: 500}
  - name: ten-percent
    type: probabilistic
    probabilistic: {sampling_percentage: 10}
`;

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
        <h3>
          Kept {fmtNum(rep.sampled_traces)} of {fmtNum(rep.traces)} traces (
          {pct(rep.sampled_traces, rep.traces)}) · {fmtNum(rep.sampled_spans)} of{" "}
          {fmtNum(rep.spans)} spans ({pct(rep.sampled_spans, rep.spans)})
        </h3>
      </div>
      {rep.warnings.map((w) => (
        <div class="banner" key={w}>
          {w}
        </div>
      ))}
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
  );
}

function Traces({ rep }: { rep: SamplingReport }): JSX.Element {
  if (rep.items.length === 0) {
    return <div class="empty">No traces.</div>;
  }
  return (
    <div class="card flush">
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
          {rep.items.map((t) => (
            <tr key={t.trace_id}>
              <td>
                <Pill state={t.sampled ? "ok" : "disabled"}>{t.sampled ? "kept" : "not kept"}</Pill>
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
  );
}

function useTraceCaptures(): CaptureInfo[] {
  const [captures, setCaptures] = useState<CaptureInfo[]>([]);
  useEffect(() => {
    api<{ captures: CaptureInfo[] }>("/captures?signal=traces").then(
      (r) => {
        setCaptures(r.captures.filter((c) => !c.tail));
      },
      () => {
        setCaptures([]);
      },
    );
  }, []);
  return captures;
}

function CaptureSelect(props: { value: string; onChange: (v: string) => void }): JSX.Element {
  const captures = useTraceCaptures();
  return (
    <select
      aria-label="Capture"
      value={props.value}
      onChange={(e) => {
        props.onChange(inputValue(e));
      }}
    >
      <option value="">Live tail</option>
      {captures.map((c) => (
        <option key={c.id} value={c.id}>
          {c.name}
        </option>
      ))}
    </select>
  );
}

export function TailSampling(): JSX.Element {
  const [policies, setPolicies] = useState(EXAMPLE);
  const [capture, setCapture] = useState("");
  const [only, setOnly] = useState<Only>("");
  const [rep, setRep] = useState<SamplingReport | null>(null);
  const [err, setErr] = useState("");
  const run = async (o: Only = only): Promise<void> => {
    try {
      setRep(
        await api<SamplingReport>("/sampling/simulate", {
          method: "POST",
          body: { capture, policies, only: o },
        }),
      );
      setErr("");
    } catch (e) {
      setErr(String(e));
    }
  };
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h3>
            Tail-sampling simulator
            <Help doc="tail-sampling.md">
              Paste a Collector config, a tail_sampling processor or a list of policies. The
              simulator runs the policies on the captured traces and shows which traces the
              Collector would keep.
            </Help>
          </h3>
        </div>
        <LintEditor lang="yaml" rows={12} label="Policies" value={policies} onInput={setPolicies} />
        <div class="inline" style={{ marginTop: "12px" }}>
          <CaptureSelect value={capture} onChange={setCapture} />
          <button class="primary" onClick={() => void run()}>
            Simulate
          </button>
          <Seg
            options={ONLY}
            value={only}
            onChange={(o) => {
              setOnly(o);
              void run(o);
            }}
            label="Show"
          />
        </div>
        {err && (
          <div class="banner error" style={{ marginTop: "10px" }}>
            {err}
          </div>
        )}
      </div>
      {rep && <Summary rep={rep} />}
      {rep && <Traces rep={rep} />}
      <ForwardSampling policies={policies} />
    </div>
  );
}
