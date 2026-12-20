// Head and tail sampling of the forwarded traces (the Sampling stage of the
// Pipeline page). Off by default. Stats and captures still see all data.
// "Simulate this change" runs the draft in the Simulation stage.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { parse } from "yaml";

import { LintEditor } from "../components/lintEditor";
import { Help } from "../components/popover";
import { Pill } from "../components/ui";
import { api } from "../lib/api";
import { fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { ForwardSampling as FS } from "../lib/samplingTypes";
import { openSimulation } from "../lib/simDraft";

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

interface Draft {
  head: string; // percentage; empty is off
  tail: boolean;
  wait: string;
}

function toDraft(s: FS): Draft {
  return {
    head: s.head ? String(s.head.sampling_percentage) : "",
    tail: Boolean(s.tail),
    wait: s.tail?.decision_wait ?? "10s",
  };
}

// toBody makes the PUT body; the tail stage uses the policies of the editor.
export function toBody(d: Draft, policies: string): FS {
  const out: FS = {};
  if (d.head.trim() !== "") {
    out.head = { sampling_percentage: Number(d.head) };
  }
  if (d.tail) {
    out.tail = { decision_wait: d.wait, policies_yaml: policies };
  }
  return out;
}

// policyList reads the policies of the editor: a "policies:" document or a
// list. Other text (a whole Collector config) gives an empty list.
export function policyList(text: string): unknown[] {
  try {
    const v: unknown = parse(text);
    if (Array.isArray(v)) {
      return v;
    }
    const p = (v as { policies?: unknown } | null)?.policies;
    return Array.isArray(p) ? p : [];
  } catch {
    return [];
  }
}

// simSections is the draft "sampling" section of the Simulation stage.
export function simSections(d: Draft, policies: string): Record<string, unknown> {
  const sampling: Record<string, unknown> = {};
  if (d.head.trim() !== "") {
    sampling.head = { sampling_percentage: Number(d.head) };
  }
  if (d.tail) {
    sampling.tail = { decision_wait: d.wait, policies: policyList(policies) };
  }
  return { sampling };
}

function StatsLine({ s }: { s: FS }): JSX.Element | null {
  const st = s.stats;
  if (!st || (!s.head && !s.tail)) {
    return null;
  }
  return (
    <div class="hint" style={{ marginTop: "8px" }}>
      Head: kept {fmtNum(st.head_kept_spans)}, dropped {fmtNum(st.head_dropped_spans)} spans · Tail:
      kept {fmtNum(st.tail_kept_traces)}, dropped {fmtNum(st.tail_dropped_traces)} traces,{" "}
      {fmtNum(st.tail_buffered)} waiting
    </div>
  );
}

function Fields(props: { draft: Draft; set: (d: Draft) => void }): JSX.Element {
  return (
    <div class="form-grid">
      <label class="field">
        Head sampling (% of traces)
        <input
          value={props.draft.head}
          placeholder="off"
          onInput={(e) => {
            props.set({ ...props.draft, head: inputValue(e) });
          }}
        />
      </label>
      <label class="field">
        Decision wait
        <input
          value={props.draft.wait}
          onInput={(e) => {
            props.set({ ...props.draft, wait: inputValue(e) });
          }}
        />
      </label>
      <div class="field check-field">
        Tail sampling
        <label class="check">
          <input
            type="checkbox"
            aria-label="Tail sampling with the policies below"
            checked={props.draft.tail}
            onChange={(e) => {
              props.set({ ...props.draft, tail: (e.target as HTMLInputElement).checked });
            }}
          />
          with the policies below
        </label>
      </div>
    </div>
  );
}

export function ForwardSampling(): JSX.Element {
  const [cur, setCur] = useState<FS | null>(null);
  const [draft, setDraft] = useState<Draft>({ head: "", tail: false, wait: "10s" });
  const [policies, setPolicies] = useState(EXAMPLE);
  const [msg, setMsg] = useState<{ error: boolean; text: string } | null>(null);
  const show = (s: FS): void => {
    setCur(s);
    setDraft(toDraft(s));
  };
  useEffect(() => {
    api<FS>("/sampling").then(
      (s) => {
        show(s);
        if (s.tail?.policies_yaml) {
          setPolicies(s.tail.policies_yaml);
        }
      },
      (e: unknown) => {
        setMsg({ error: true, text: String(e) });
      },
    );
  }, []);
  const apply = async (): Promise<void> => {
    try {
      show(await api<FS>("/sampling", { method: "PUT", body: toBody(draft, policies) }));
      setMsg({ error: false, text: "Applied to the forwarded traces." });
    } catch (e) {
      setMsg({ error: true, text: String(e) });
    }
  };
  const on = Boolean(cur?.head ?? cur?.tail);
  return (
    <div class="card">
      <div class="head">
        <h2>
          Sampling of the forwarded traces
          <Help doc="sampling.md">
            The proxy drops the traces that the sampling does not keep. Tail sampling holds the
            spans for the decision wait and keeps a trace when a Collector tail_sampling policy
            keeps it. Simulate this change to see which captured traces the policies keep. Save the
            config file in Settings to keep the sampling.
          </Help>
        </h2>
        <Pill state={on ? "ok" : "disabled"}>{on ? "on" : "off"}</Pill>
      </div>
      <Fields draft={draft} set={setDraft} />
      <LintEditor
        lang="yaml"
        rows={10}
        label="Tail-sampling policies"
        value={policies}
        onInput={setPolicies}
        actions={
          <>
            <button
              aria-label="Simulate this change"
              onClick={() => {
                openSimulation(simSections(draft, policies));
              }}
            >
              Simulate<span class="wide-only"> this change</span>
            </button>
            <button class="primary" aria-label="Apply to forwarding" onClick={() => void apply()}>
              Apply<span class="wide-only"> to forwarding</span>
            </button>
          </>
        }
      />
      {cur && <StatsLine s={cur} />}
      {msg && (
        <div class={`banner ${msg.error ? "error" : ""}`} style={{ marginTop: "10px" }}>
          {msg.text}
        </div>
      )}
    </div>
  );
}
