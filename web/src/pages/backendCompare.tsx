// Backends: send the same captured items to several destinations and
// compare their answers. It sends real data, so the user starts it.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { ErrorBanner, Pill, SignalChecks } from "../components/ui";
import { api, message } from "../lib/api";
import { ofIngestor, onMain } from "../lib/features";
import type { CompareDest, CompareResult } from "../lib/compareTypes";
import { fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { DestStatus, Signal } from "../lib/types";
import { toWindow, useCaptures, WindowPicker, type WindowForm } from "./captureDiff";

function codes(d: CompareDest): string {
  return d.codes.map((c) => `${c.value} ×${fmtNum(c.count)}`).join(", ");
}

function DestRow({ d }: { d: CompareDest }): JSX.Element {
  const state = d.failed > 0 ? "error" : d.partial > 0 ? "warn" : "ok";
  return (
    <tr>
      <td>
        <Pill state={state}>{d.failed > 0 ? "failed" : d.partial > 0 ? "partial" : "ok"}</Pill>
      </td>
      <td>
        {d.name}
        <div class="hint">{d.protocol}</div>
        <div class="hint narrow-only">
          {fmtNum(d.accepted)} accepted · {fmtNum(d.rejected)} rejected · p50 {d.latency_ms.p50} ms
          · {codes(d)}
        </div>
        {d.errors.length > 0 && (
          <ul class="violations small">
            {d.errors.map((e) => (
              <li key={e.value}>
                {e.value} <strong>· {e.count === 1 ? "1 time" : `${fmtNum(e.count)} times`}</strong>
              </li>
            ))}
          </ul>
        )}
      </td>
      <td class="num wide-only">
        {fmtNum(d.ok)} / {fmtNum(d.partial)} / {fmtNum(d.failed)}
      </td>
      <td class="num wide-only">{fmtNum(d.accepted)}</td>
      <td class="num wide-only">{fmtNum(d.rejected)}</td>
      <td class="num wide-only">{d.latency_ms.p50}</td>
      <td class="num wide-only">{d.latency_ms.max}</td>
      <td class="small wide-only">{codes(d)}</td>
    </tr>
  );
}

export function CompareResultView({ res }: { res: CompareResult }): JSX.Element {
  return (
    <>
      <div class="card">
        <div class="head">
          <h2>Differences</h2>
          {res.ingestor && <span class="hint">via ingestor {res.ingestor}</span>}
        </div>
        {res.differences.length === 0 ? (
          <p class="hint">The destinations gave the same answers.</p>
        ) : (
          <ul class="violations">
            {res.differences.map((t) => (
              <li key={t}>{t}</li>
            ))}
          </ul>
        )}
      </div>
      <div class="card flush">
        <div class="head">
          <h2>
            Answers <Pill state="warn">live delivery</Pill>
          </h2>
          <div class="head-tools hint">
            {fmtNum(res.items)} items in {fmtNum(res.requests)} requests to each destination ·{" "}
            {fmtNum(Math.round(res.duration_ms))} ms
            {res.skipped > 0 && ` · ${fmtNum(res.skipped)} older items not sent`}
          </div>
        </div>
        <table class="contract-rules">
          <thead>
            <tr>
              <th>Status</th>
              <th>Destination</th>
              <th class="num wide-only">OK / partial / failed</th>
              <th class="num wide-only">Accepted</th>
              <th class="num wide-only">Rejected</th>
              <th class="num wide-only">p50 ms</th>
              <th class="num wide-only">Max ms</th>
              <th class="wide-only">Codes</th>
            </tr>
          </thead>
          <tbody>
            {res.destinations.map((d) => (
              <DestRow key={d.name} d={d} />
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

function numField(label: string, value: number, set: (n: number) => void): JSX.Element {
  return (
    <label class="field">
      {label}
      <input
        type="number"
        min="1"
        value={value}
        onInput={(e) => {
          set(Number(e.currentTarget.value));
        }}
      />
    </label>
  );
}

// useDestNames lists the destinations of the signal (on Main: of the
// selected ingestor).
function useDestNames(signal: Signal): string[] {
  const [all] = usePoll(
    () => api<{ destinations: DestStatus[] }>(ofIngestor("/destinations")),
    [],
    10000,
  );
  return (all?.destinations ?? [])
    .filter((d) => d.config.signals.includes(signal))
    .map((d) => d.config.name);
}

export function BackendCompare({ signal }: { signal: Signal }): JSX.Element {
  const captures = useCaptures(signal);
  const names = useDestNames(signal);
  // Main has no live tails: it compares a consolidated capture.
  const first = onMain() ? "" : `tail-${signal}`;
  const [win, setWin] = useState<WindowForm>({ capture: first, from: "", to: "" });

  const [picked, setPicked] = useState<string[] | null>(null);
  const [limit, setLimit] = useState(1000);
  const [batch, setBatch] = useState(100);
  const [res, setRes] = useState<CompareResult | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const chosen = picked ?? names;
  const run = async (): Promise<void> => {
    setBusy(true);
    try {
      const w = toWindow({ ...win, capture: win.capture || (captures[0]?.id ?? "") });
      const body = { ...w, destinations: chosen, limit, batch_size: batch };
      setRes(await api<CompareResult>(ofIngestor("/compare"), { method: "POST", body }));
      setErr("");
    } catch (e) {
      setRes(null);
      setErr(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h2>
            Compare backends <Pill state="warn">live</Pill>
            <Help doc="compare-destinations.md">
              Sends the same captured items to each chosen destination, one attempt per request, and
              compares the answers: accepted and rejected items, codes, errors and latency. The
              backends get real data.
            </Help>
          </h2>
        </div>
        <div class="stack">
          <WindowPicker
            side="to send"
            label="Capture"
            captures={captures}
            value={win}
            onChange={setWin}
          />
          <div class="field" role="group" aria-label="Destinations">
            Destinations (2 to 8)
            <div class="inline">
              <SignalChecks all={names} value={chosen} onChange={setPicked} />
            </div>
          </div>
          <div class="form-grid">
            {numField("Items (newest, max 10,000)", limit, setLimit)}
            {numField("Items per request (max 1,000)", batch, setBatch)}
          </div>
        </div>
        <div class="inline mt-3">
          <button
            class="primary"
            disabled={busy || chosen.length < 2}
            aria-busy={busy}
            onClick={() => void run()}
          >
            Compare backends
          </button>
          <span class="hint">
            Live delivery: the destinations get real data, also a disabled one. Nothing is
            simulated.
          </span>
        </div>
        <ErrorBanner text={err} />
      </div>
      {res && <CompareResultView res={res} />}
    </div>
  );
}
