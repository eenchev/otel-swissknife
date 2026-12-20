// Values that look like personal data or secrets, with a one-click redact
// step for the forwarded data.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, HeadAction, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { ago, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { Signal } from "../lib/types";

interface PIIFinding {
  kind: string;
  level: "high" | "medium" | "low";
  where: string;
  key: string;
  example: string;
  services: string[];
  count: number;
  last_seen: string;
}

export interface PIIReport {
  findings: PIIFinding[];
  scanned: number;
  overflow: number;
}

const KINDS: Record<string, string> = {
  email: "e-mail",
  credit_card: "card number",
  us_ssn: "US SSN",
  iban: "IBAN",
  jwt: "JWT",
  bearer_token: "bearer token",
  api_key: "API key",
  ip_address: "IP address",
  secret_key: "secret value",
};

const LEVEL: Record<string, string> = { high: "error", medium: "warn", low: "disabled" };

function Row(props: { f: PIIFinding; redact: (f: PIIFinding) => void }): JSX.Element {
  const { f } = props;
  return (
    <tr>
      <td>
        <Pill state={LEVEL[f.level] ?? "warn"}>{KINDS[f.kind] ?? f.kind}</Pill>
      </td>
      <td class="small">{f.where}</td>
      <td class="mono trunc">{f.key || "–"}</td>
      <td class="mono small">{f.example}</td>
      <td class="small trunc">{f.services.join(", ") || "–"}</td>
      <td class="num">{fmtNum(f.count)}</td>
      <td class="small hint">{ago(f.last_seen)}</td>
      <td>
        <button
          class="ghost small"
          onClick={() => {
            props.redact(f);
          }}
        >
          Redact
        </button>
      </td>
    </tr>
  );
}

export function PII(props: { signal: Signal; live: boolean }): JSX.Element {
  const { signal, live } = props;
  const [rep, err, reload] = usePoll(
    () => api<PIIReport>(`/pii?signal=${signal}`),
    [signal],
    3000,
    live,
  );
  const [msg, setMsg] = useState<{ error: boolean; text: string } | null>(null);
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const redact = async (f: PIIFinding): Promise<void> => {
    try {
      const r = await api<{ step: { name: string }; added: boolean }>("/pii/redact", {
        method: "POST",
        body: { signal, where: f.where, key: f.key, kind: f.kind },
      });
      setMsg({
        error: false,
        text: r.added
          ? `Added the step "${r.step.name}".`
          : `The step "${r.step.name}" is already there.`,
      });
    } catch (e) {
      setMsg({ error: true, text: String(e) });
    }
  };
  const clear = async (): Promise<void> => {
    await api(`/pii?signal=${signal}`, { method: "DELETE" });
    reload();
  };
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          Personal data and secrets · {fmtNum(rep.scanned)} items scanned
          {rep.overflow > 0 && ` · ${fmtNum(rep.overflow)} more not listed`}
        </h2>
        <HeadAction icon="clear" label="Clear" onClick={() => void clear()} />
      </div>
      {msg && (
        <div class={`banner ${msg.error ? "error" : ""}`}>
          {msg.text} <a href="#/pipeline?stage=transforms">Open Transforms</a>
        </div>
      )}
      {rep.findings.length === 0 ? (
        <div class="empty">Nothing found.</div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Kind</th>
              <th>Where</th>
              <th>Key</th>
              <th>Example (masked)</th>
              <th>Services</th>
              <th class="num">Count</th>
              <th>Last seen</th>
              <th>
                <span class="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rep.findings.map((f) => (
              <Row key={f.kind + f.where + f.key} f={f} redact={(x) => void redact(x)} />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
