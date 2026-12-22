// Values that look like personal data or secrets, with a one-click redact
// step for the forwarded data.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { FindingsCard, useReport, Waiting } from "../components/findings";
import { MANAGED, useManaged } from "../components/managed";
import { Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { onMain } from "../lib/features";
import { ago, fmtNum } from "../lib/format";
import type { Signal } from "../lib/types";
import { PublishState } from "./clusterPublish";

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
  /** reset_at is the clear of Main, if any. */
  reset_at?: string;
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
  const managed = useManaged("processors");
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
          disabled={managed}
          title={managed ? MANAGED : undefined}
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
  const { signal } = props;
  const { rep, err, clear } = useReport<PIIReport>("/pii", signal, props.live);
  const [msg, setMsg] = useState<{ error: boolean; text: string } | null>(null);
  // On Main, the revision of the cluster settings that has the step.
  const [revision, setRevision] = useState("");
  if (!rep) {
    return <Waiting err={err} />;
  }
  const redact = async (f: PIIFinding): Promise<void> => {
    setRevision("");
    if (onMain()) {
      setMsg({ error: false, text: "Checking the step on the running ingestors…" });
    }
    try {
      const r = await api<{ step: { name: string }; added: boolean; revision?: string }>(
        "/pii/redact",
        { method: "POST", body: { signal, where: f.where, key: f.key, kind: f.kind } },
      );
      setRevision(r.revision ?? "");
      setMsg({
        error: false,
        text: r.added
          ? `Added the step "${r.step.name}".`
          : `The step "${r.step.name}" is already there.`,
      });
    } catch (e) {
      setMsg({ error: true, text: message(e) });
    }
  };
  return (
    <FindingsCard
      resetAt={rep.reset_at}
      title={
        <>
          Personal data and secrets · {fmtNum(rep.scanned)} items scanned
          {rep.overflow > 0 && ` · ${fmtNum(rep.overflow)} more not listed`}
        </>
      }
      clear={clear}
      columns={[
        "Kind",
        "Where",
        "Key",
        "Example (masked)",
        "Services",
        ["Count", "num"],
        "Last seen",
        ["Actions", "sr-only"],
      ]}
      rows={rep.findings}
      empty="Nothing found."
      rowKey={(f) => f.kind + f.where + f.key}
      row={(f) => <Row f={f} redact={(x) => void redact(x)} />}
    >
      {msg && (
        <div class={`banner ${msg.error ? "error" : ""}`}>
          {msg.text} <a href="#/pipeline?stage=transforms">Open Transforms</a>
        </div>
      )}
      {revision && <PublishState revision={revision} />}
    </FindingsCard>
  );
}
