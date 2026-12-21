// The result of a connection test: one row per step, with the hint for a
// failure and the TLS details.
import type { JSX } from "preact";

import { useState } from "preact/hooks";

import { ofIngestor } from "../lib/features";
import { api, message } from "../lib/api";
import { fmtTime } from "../lib/format";
import type { ConnReport, ConnStep, TLSInfo } from "../lib/types";
import { CloseButton, Pill } from "./ui";

// testConnection tests a configured destination.
function testConnection(name: string): Promise<ConnReport> {
  return api<ConnReport>(ofIngestor(`/destinations/${encodeURIComponent(name)}/test`), {
    method: "POST",
  });
}

// useConnTest runs tests; the report or the error of the last one.
export function useConnTest(): {
  report: ConnReport | null;
  error: string | null;
  test: (name: string) => void;
  clear: () => void;
} {
  const [report, setReport] = useState<ConnReport | null>(null);
  const [error, setError] = useState<string | null>(null);
  const clear = (): void => {
    setReport(null);
    setError(null);
  };
  const test = (name: string): void => {
    clear();
    testConnection(name).then(setReport, (e: unknown) => {
      setError(message(e));
    });
  };
  return { report, error, test, clear };
}

const STATE: Record<string, string> = { ok: "ok", warn: "warn", fail: "error", skip: "disabled" };
const STEP_NAMES: Record<string, string> = {
  dns: "DNS",
  tcp: "TCP connect",
  tls: "TLS",
  otlp: "OTLP export",
  kafka: "Kafka",
};

function TLSDetails({ info }: { info: TLSInfo }): JSX.Element {
  return (
    <details class="small">
      <summary>
        {info.version || "handshake"} · client certificate{" "}
        {info.client_cert_requested
          ? info.client_cert_sent
            ? "requested, sent"
            : "requested, none sent"
          : "not requested"}
      </summary>
      {info.cipher && <div class="hint">Cipher: {info.cipher}</div>}
      {info.chain.map((c, i) => (
        <div key={i} class="cert">
          <div class="mono">{c.subject}</div>
          <div class="hint">
            issued by {c.issuer} · valid {fmtTime(c.not_before)} to {fmtTime(c.not_after)}
            {c.dns_names && ` · names: ${c.dns_names.join(", ")}`}
          </div>
        </div>
      ))}
    </details>
  );
}

function StepRow({ s }: { s: ConnStep }): JSX.Element {
  return (
    <tr>
      <td>
        <Pill state={STATE[s.status] ?? "disabled"}>{s.status}</Pill>
      </td>
      <td>
        <b>{STEP_NAMES[s.name] ?? s.name}</b>
        <div class="hint mono">{s.target}</div>
      </td>
      <td>
        {s.detail && <div class="small">{s.detail}</div>}
        {s.hint && <div class="conn-hint">{s.hint}</div>}
        {s.tls && <TLSDetails info={s.tls} />}
      </td>
      <td class="num hint">{s.ms ? `${s.ms.toFixed(1)} ms` : ""}</td>
    </tr>
  );
}

export function ConnTestResult({
  report,
  onClose,
}: {
  report: ConnReport;
  onClose?: () => void;
}): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          Connection test · {report.destination}{" "}
          <Pill state={report.ok ? "ok" : "error"}>{report.ok ? "passed" : "failed"}</Pill>
        </h2>
        {onClose && <CloseButton onClick={onClose} />}
      </div>
      <table>
        <tbody>
          {report.steps.map((s, i) => (
            <StepRow key={i} s={s} />
          ))}
        </tbody>
      </table>
    </div>
  );
}
