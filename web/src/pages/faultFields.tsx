// Fault injection for a destination: latency, errors, timeouts, partial success.
import type { JSX } from "preact";

import { Check } from "../components/ui";
import { inputValue } from "../lib/hooks";
import type { Faults } from "../lib/types";

export const FAULT_CODES = [
  "unavailable",
  "resource_exhausted",
  "internal",
  "invalid_argument",
  "deadline_exceeded",
  "unauthenticated",
];

const PERCENTS = ["error_percent", "timeout_percent", "partial_percent"] as const;

// cleanFaults drops empty fields; undefined when nothing is set.
export function cleanFaults(f: Faults | undefined): Faults | undefined {
  if (!f) {
    return undefined;
  }
  const out: Faults = {};
  if (f.latency) {
    out.latency = f.latency;
  }
  if (f.jitter) {
    out.jitter = f.jitter;
  }
  for (const k of PERCENTS) {
    const v = Number(f[k]);
    if (v > 0) {
      out[k] = v;
    }
  }
  if (out.error_percent) {
    out.error_code = f.error_code ?? FAULT_CODES[0];
  }
  if (out.partial_percent && Number(f.partial_rejected) > 0) {
    out.partial_rejected = Number(f.partial_rejected);
  }
  if (!Object.keys(out).length) {
    return undefined;
  }
  return f.disabled ? { ...out, disabled: true } : out;
}

type Set = (p: Partial<Faults>) => void;

function Num(props: {
  label: string;
  k: (typeof PERCENTS)[number] | "partial_rejected";
  f: Faults;
  set: Set;
}): JSX.Element {
  return (
    <label class="field">
      {props.label}
      <input
        type="number"
        min="0"
        max={props.k === "partial_rejected" ? undefined : 100}
        value={props.f[props.k] ?? ""}
        placeholder="0"
        onInput={(e) => {
          props.set({ [props.k]: Number(inputValue(e)) });
        }}
      />
    </label>
  );
}

function Text(props: { label: string; k: "latency" | "jitter"; f: Faults; set: Set }): JSX.Element {
  return (
    <label class="field">
      {props.label}
      <input
        class="mono"
        value={props.f[props.k] ?? ""}
        placeholder="e.g. 200ms"
        onInput={(e) => {
          props.set({ [props.k]: inputValue(e) });
        }}
      />
    </label>
  );
}

export function FaultFields(props: {
  faults: Faults | undefined;
  onChange: (f: Faults) => void;
}): JSX.Element {
  const f = props.faults ?? {};
  const set: Set = (p) => {
    props.onChange({ ...f, ...p });
  };
  const c = { f, set };
  return (
    <div>
      <div class="section-title">Fault injection (to test exporter retries)</div>
      <div class="form-grid">
        <Text label="Added latency" k="latency" {...c} />
        <Text label="+ random jitter up to" k="jitter" {...c} />
        <Num label="Errors (% of sends)" k="error_percent" {...c} />
        <label class="field">
          Error
          <select
            value={f.error_code ?? FAULT_CODES[0]}
            onChange={(e) => {
              set({ error_code: inputValue(e) });
            }}
          >
            {FAULT_CODES.map((code) => (
              <option key={code}>{code}</option>
            ))}
          </select>
        </label>
        <Num label="Timeouts (% of sends)" k="timeout_percent" {...c} />
        <Num label="Partial success (% of sends)" k="partial_percent" {...c} />
        <Num label="Items rejected per partial" k="partial_rejected" {...c} />
      </div>
      <div class="inline" style={{ marginTop: "8px" }}>
        <Check
          checked={!!f.disabled}
          onChange={(disabled) => {
            set({ disabled });
          }}
        >
          pause faults (keep the settings)
        </Check>
        <span class="hint">
          Errors and timeouts are answered without sending. With this as primary, exporters see them
          as real backend answers.
        </span>
      </div>
    </div>
  );
}
