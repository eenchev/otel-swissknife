// Contracts: check a capture against a telemetry contract (YAML or JSON).
// The contract text stays in the browser, one per signal, so that a user
// can paste the contract of a repository and run it again later.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { LintEditor } from "../components/lintEditor";
import { Help } from "../components/popover";
import { ActIcon, ErrorBanner, HeadAction, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import type { ContractProblem, ContractResult, ContractRule } from "../lib/contractTypes";
import { fmtNum } from "../lib/format";
import type { Signal } from "../lib/types";
import { toWindow, useCaptures, WindowPicker, type WindowForm } from "./captureDiff";

const STORE = "osk-contracts";

const EXAMPLES: Record<Signal, string> = {
  traces: `version: 1
name: my-service
rules:
  - name: spans have a service
    signal: traces
    require: [resource.service.name, resource.service.version]
  - name: HTTP server spans
    signal: traces
    when:
      - {field: kind, op: eq, value: server}
    require: [attributes.http.request.method, attributes.http.route]
    forbid: [attributes.http.method]
    cardinality:
      - {field: attributes.http.route, max: 50}
`,
  metrics: `version: 1
name: my-service
rules:
  - name: metrics have a unit
    signal: metrics
    expect:
      - {field: metric.unit, op: exists}
  - name: series per metric
    signal: metrics
    cardinality:
      - {field: series, max: 1000, per: metric.name}
`,
  logs: `version: 1
name: my-service
rules:
  - name: logs have a service
    signal: logs
    require: [resource.service.name]
  - name: no personal data
    signal: logs
    severity: warning
    forbid: [attributes.user.email]
`,
  profiles: `version: 1
name: my-service
rules:
  - name: profiles have a service
    signal: profiles
    require: [resource.service.name]
`,
};

function loadText(signal: Signal): string {
  try {
    const all = JSON.parse(localStorage.getItem(STORE) ?? "{}") as Partial<Record<Signal, string>>;
    return all[signal] ?? EXAMPLES[signal];
  } catch {
    return EXAMPLES[signal];
  }
}

function saveText(signal: Signal, text: string): void {
  try {
    const all = JSON.parse(localStorage.getItem(STORE) ?? "{}") as Record<string, string>;
    all[signal] = text;
    localStorage.setItem(STORE, JSON.stringify(all));
  } catch {
    // A full or blocked storage only loses the draft.
  }
}

const STATUS: Record<ContractRule["status"], string> = { pass: "ok", fail: "error", skip: "idle" };

function statusPill(r: ContractRule): JSX.Element {
  if (r.status === "fail" && r.severity === "warning") {
    return <Pill state="warn">warning</Pill>;
  }
  return <Pill state={STATUS[r.status]}>{r.status}</Pill>;
}

function Problem(props: { v: ContractProblem; signal: Signal; capture: string }): JSX.Element {
  const { v, signal, capture } = props;
  const where = [v.service, v.trace_id && `trace ${v.trace_id.slice(0, 8)}…`].filter(Boolean);
  return (
    <li>
      <span class="mono">
        {v.check}
        {v.field && ` ${v.field}`}
      </span>
      : {v.detail}
      {v.count > 1 && <strong> · {fmtNum(v.count)} times</strong>}
      {v.item && (
        <>
          {v.count > 1 ? " · e.g. " : " · "}
          {v.seq ? (
            <a href={`#/${signal}?tab=captures&capture=${capture}&item=${String(v.seq)}`}>
              {v.item}
            </a>
          ) : (
            v.item
          )}
        </>
      )}
      {where.length > 0 && <span class="hint"> · {where.join(" · ")}</span>}
    </li>
  );
}

function RuleRow(props: { r: ContractRule; signal: Signal; capture: string }): JSX.Element {
  const { r, signal, capture } = props;
  return (
    <tr>
      <td>{statusPill(r)}</td>
      <td>
        {r.name}
        {r.description && <div class="hint">{r.description}</div>}
        <div class="hint narrow-only">
          {r.signal} · {fmtNum(r.failed)} of {plural(r.checked, "item")} failed ·{" "}
          {plural(r.violations, "violation")}
        </div>
        {r.problems.length > 0 && (
          <ul class="violations small">
            {r.problems.map((v, i) => (
              <Problem key={i} v={v} signal={signal} capture={capture} />
            ))}
          </ul>
        )}
      </td>
      <td class="small wide-only">{r.signal}</td>
      <td class="num wide-only">{fmtNum(r.checked)}</td>
      <td class="num wide-only">{fmtNum(r.failed)}</td>
      <td class="num wide-only">{fmtNum(r.violations)}</td>
    </tr>
  );
}

function plural(n: number, noun: string): string {
  return `${fmtNum(n)} ${noun}${n === 1 ? "" : "s"}`;
}

export function ContractResultView(props: {
  res: ContractResult;
  signal: Signal;
  capture: string;
}): JSX.Element {
  const { res, signal, capture } = props;
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          {res.contract || "Contract"}{" "}
          <Pill state={res.passed ? "ok" : "error"}>{res.passed ? "passed" : "failed"}</Pill>
        </h2>
        <div class="head-tools hint">
          {plural(res.errors, "error")} · {plural(res.warnings, "warning")} ·{" "}
          {plural(res.items, "item")}
        </div>
      </div>
      <table class="contract-rules">
        <thead>
          <tr>
            <th>Status</th>
            <th>Rule</th>
            <th class="wide-only">Signal</th>
            <th class="num wide-only">Checked</th>
            <th class="num wide-only">Failed</th>
            <th class="num wide-only">Violations</th>
          </tr>
        </thead>
        <tbody>
          {res.rules.map((r) => (
            <RuleRow key={r.name} r={r} signal={signal} capture={capture} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

function OpenFile({ onText }: { onText: (t: string) => void }): JSX.Element {
  return (
    <label class="head-act" title="Open a contract file (YAML or JSON)">
      <ActIcon name="import" size={14} />
      <span>Open file</span>
      <input
        type="file"
        accept=".yaml,.yml,.json"
        hidden
        onChange={(e) => {
          const f = e.currentTarget.files?.[0];
          e.currentTarget.value = "";
          if (f) {
            void f.text().then(onText);
          }
        }}
      />
    </label>
  );
}

export function Contracts({ signal }: { signal: Signal }): JSX.Element {
  const captures = useCaptures(signal);
  const [win, setWin] = useState<WindowForm>({ capture: `tail-${signal}`, from: "", to: "" });
  const [text, setText] = useState(() => loadText(signal));
  const [res, setRes] = useState<ContractResult | null>(null);
  const [err, setErr] = useState("");
  const edit = (t: string): void => {
    setText(t);
    saveText(signal, t);
  };
  const run = async (): Promise<void> => {
    try {
      setRes(
        await api<ContractResult>("/contracts/check", {
          method: "POST",
          body: { contract: text, ...toWindow(win) },
        }),
      );
      setErr("");
    } catch (e) {
      setRes(null);
      setErr(message(e));
    }
  };
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h2>
            Check a contract
            <Help doc="contracts.md">
              A contract has rules that your telemetry must obey: required, forbidden and allowed
              attributes, types, expected values and cardinality limits. The same file runs in CI
              with otel-swissknife contract check. The text stays in this browser.
            </Help>
          </h2>
          <div class="head-acts">
            <OpenFile onText={edit} />
            <HeadAction
              icon="reset"
              label="Example"
              title="Replace the text with an example contract"
              onClick={() => {
                edit(EXAMPLES[signal]);
              }}
            />
          </div>
        </div>
        <div class="stack">
          <WindowPicker
            side="to check"
            label="Capture"
            captures={captures}
            value={win}
            onChange={setWin}
          />
          <LintEditor
            value={text}
            onInput={edit}
            lang="yaml"
            label="Contract"
            list={false}
            rows={Math.min(24, Math.max(8, text.split("\n").length + 1))}
          />
        </div>
        <div class="inline" style={{ marginTop: "12px" }}>
          <button class="primary" onClick={() => void run()}>
            Check contract
          </button>
        </div>
        <ErrorBanner text={err} />
      </div>
      {res && <ContractResultView res={res} signal={signal} capture={win.capture} />}
    </div>
  );
}
