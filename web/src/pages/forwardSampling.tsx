// Head and tail sampling of the forwarded traces (the Sampling stage of the
// Pipeline page). Off by default. Stats and captures still see all data.
// "Simulate this change" runs the draft in the Simulation stage.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { parse } from "yaml";

import { LintEditor } from "../components/lintEditor";
import { Help } from "../components/popover";
import { Pill } from "../components/ui";
import { ofIngestor } from "../lib/features";
import { api, message } from "../lib/api";
import { fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { ForwardSampling as FS } from "../lib/samplingTypes";
import { openSimulation } from "../lib/simDraft";
import { PublishState, useMainPublish } from "./clusterPublish";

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

// Draft is the form. Each stage is off when its field is empty: head
// sampling with no percentage, tail sampling with no policies.
interface Draft {
  head: string; // percentage; empty is off
  wait: string;
}

function toDraft(s: FS): Draft {
  return {
    head: s.head ? String(s.head.sampling_percentage) : "",
    wait: s.tail?.decision_wait ?? "10s",
  };
}

const tailOn = (policies: string): boolean => policies.trim() !== "";

// toBody makes the PUT body; the tail stage uses the policies of the editor.
export function toBody(d: Draft, policies: string): FS {
  const out: FS = {};
  if (d.head.trim() !== "") {
    out.head = { sampling_percentage: Number(d.head) };
  }
  if (tailOn(policies)) {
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
  if (tailOn(policies)) {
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
    <div class="hint mt-2">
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
        Tail decision wait
        <input
          value={props.draft.wait}
          onInput={(e) => {
            props.set({ ...props.draft, wait: inputValue(e) });
          }}
        />
      </label>
    </div>
  );
}

// useSampling loads the live sampling into the form and applies the form.
function useSampling() {
  const [cur, setCur] = useState<FS | null>(null);
  const [draft, setDraft] = useState<Draft>({ head: "", wait: "10s" });
  const [policies, setPolicies] = useState("");
  const [msg, setMsg] = useState<{ error: boolean; text: string } | null>(null);
  const show = (s: FS): void => {
    setCur(s);
    setDraft(toDraft(s));
  };
  useEffect(() => {
    api<FS>(ofIngestor("/sampling")).then(
      (s) => {
        show(s);
        if (s.tail?.policies_yaml) {
          setPolicies(s.tail.policies_yaml);
        }
      },
      (e: unknown) => {
        setMsg({ error: true, text: message(e) });
      },
    );
  }, []);
  const pub = useMainPublish("sampling");
  const apply = async (): Promise<void> => {
    try {
      if (pub.main) {
        const err = await pub.publish(toBody(draft, policies));
        setMsg(err ? { error: true, text: err } : null);
        return;
      }
      show(await api<FS>("/sampling", { method: "PUT", body: toBody(draft, policies) }));
      setMsg({ error: false, text: "Applied to the forwarded traces." });
    } catch (e) {
      setMsg({ error: true, text: message(e) });
    }
  };
  return { cur, draft, setDraft, policies, setPolicies, msg, apply, published: pub.published };
}

export function ForwardSampling(): JSX.Element {
  const { cur, draft, setDraft, policies, setPolicies, msg, apply, published } = useSampling();
  const on = Boolean(cur?.head ?? cur?.tail);
  return (
    <div class="card">
      <div class="head">
        <h2>
          Sampling of the forwarded traces
          <Help doc="sampling.md">
            The proxy drops the traces that the sampling does not keep. Tail sampling holds the
            spans for the decision wait and keeps a trace when a Collector tail_sampling policy
            keeps it. Simulate this change to see which captured traces the policies keep.
          </Help>
        </h2>
        <Pill state={on ? "ok" : "disabled"}>{on ? "on" : "off"}</Pill>
      </div>
      <Fields draft={draft} set={setDraft} />
      <label class="field">
        Tail-sampling policies (empty: off)
        <LintEditor
          lang="yaml"
          rows={10}
          label="Tail-sampling policies"
          value={policies}
          placeholder={EXAMPLE}
          onInput={setPolicies}
          actions={
            <>
              {!tailOn(policies) && (
                <button
                  class="ghost"
                  title="Put example policies in the editor"
                  onClick={() => {
                    setPolicies(EXAMPLE);
                  }}
                >
                  Example
                </button>
              )}
              <button
                aria-label="Simulate this change"
                onClick={() => {
                  openSimulation(simSections(draft, policies));
                }}
              >
                <span>
                  Simulate<span class="wide-only"> this change</span>
                </span>
              </button>
              <button class="primary" onClick={() => void apply()}>
                Apply
              </button>
            </>
          }
        />
      </label>
      {cur && <StatsLine s={cur} />}
      {msg && <div class={`banner mt-3 ${msg.error ? "error" : ""}`}>{msg.text}</div>}
      {published !== null && <PublishState version={published} />}
    </div>
  );
}
