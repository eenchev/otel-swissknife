// The hot functions of the captured profiles: the self and total value of
// each function, for one sample type.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, Loading, Seg } from "../components/ui";
import { api } from "../lib/api";
import { fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { FunctionStat, ProfileFunctions as Answer } from "../lib/profileTypes";

// fmtValue writes a sample value in its unit (from type/unit).
export function fmtValue(v: number, sampleType: string): string {
  const unit = sampleType.split("/")[1] ?? "";
  if (unit === "bytes") {
    return fmtBytes(v);
  }
  if (unit === "nanoseconds") {
    return v >= 1e9 ? `${(v / 1e9).toFixed(2)} s` : `${(v / 1e6).toFixed(1)} ms`;
  }
  return fmtNum(v);
}

function pct(v: number, sum: number): string {
  return sum > 0 ? `${((100 * v) / sum).toFixed(1)}%` : "–";
}

function Row(props: { f: FunctionStat; sum: number; sampleType: string }): JSX.Element {
  const { f, sum, sampleType } = props;
  const width = sum > 0 ? (100 * f.self) / sum : 0;
  return (
    <tr>
      <td class="bar-cell trunc mono" title={f.function}>
        <div class="bar" style={{ width: `${String(width)}%` }} />
        <span>{f.function}</span>
      </td>
      <td class="num">{fmtValue(f.self, sampleType)}</td>
      <td class="num">{pct(f.self, sum)}</td>
      <td class="num">{fmtValue(f.total, sampleType)}</td>
      <td class="num">{pct(f.total, sum)}</td>
    </tr>
  );
}

export function ProfileFunctions(props: { live: boolean }): JSX.Element {
  const [want, setWant] = useState("");
  const [ans, err] = usePoll(
    () => api<Answer>(`/profiles/functions?limit=200&sample_type=${encodeURIComponent(want)}`),
    [want],
    5000,
    props.live,
  );
  if (!ans) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const sum = ans.functions.reduce((s, f) => s + f.self, 0);
  const options = ans.sample_types.map((t) => [t, t] as const);
  return (
    <div class="card flush">
      <div class="head">
        <h3>
          Functions of {fmtNum(ans.profiles)} captured profiles (live tail) · self: the function is
          the leaf frame · total: the function is anywhere in the stack
        </h3>
        {options.length > 1 && <Seg options={options} value={ans.sample_type} onChange={setWant} />}
      </div>
      {ans.functions.length === 0 ? (
        <div class="empty">No profiles yet.</div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Function</th>
              <th class="num">Self</th>
              <th class="num">Self %</th>
              <th class="num">Total</th>
              <th class="num">Total %</th>
            </tr>
          </thead>
          <tbody>
            {ans.functions.map((f) => (
              <Row key={f.function} f={f} sum={sum} sampleType={ans.sample_type} />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
