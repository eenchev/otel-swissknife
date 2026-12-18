// The sampling part of a capture filter.
import type { JSX } from "preact";

import { inputValue } from "../lib/hooks";
import type { Sampling, Signal } from "../lib/types";
import { Select } from "../components/select";

const KEY_HINT: Record<Signal, string> = {
  metrics: "metric.name",
  traces: "name",
  logs: "resource.service.name",
  profiles: "sample_type",
};

type Set = (p: Partial<Sampling>) => void;

interface FieldProps {
  label: string;
  k: "per_second" | "burst" | "max_per_key" | "max_items_per_request" | "key" | "window";
  s: Sampling;
  set: Set;
  placeholder: string;
  text?: boolean;
}

function Field({ label, k, s, set, placeholder, text }: FieldProps): JSX.Element {
  return (
    <label class="field">
      {label}
      <input
        type={text ? "text" : "number"}
        min="0"
        class={k === "key" ? "mono" : undefined}
        list={k === "key" ? "osk-fields" : undefined}
        value={s[k] ?? ""}
        placeholder={placeholder}
        onInput={(e) => {
          set({ [k]: inputValue(e) });
        }}
      />
    </label>
  );
}

function Probabilistic({ signal, s, set }: { signal: Signal; s: Sampling; set: Set }): JSX.Element {
  return (
    <>
      <label class="field">
        Probabilistic
        <Select
          value={s.mode ?? ""}
          options={[
            { value: "", label: "keep all matches" },
            { value: "percent", label: "percent of items" },
            ...(signal !== "metrics" && signal !== "profiles"
              ? [{ value: "trace", label: "percent of traces (whole traces kept)" }]
              : []),
          ]}
          onChange={(v) => {
            set({ mode: v, percent: s.percent ?? 10 });
          }}
        />
      </label>
      {s.mode && (
        <label class="field">
          Percent: {String(s.percent ?? 0)}%
          <input
            type="range"
            min="0.1"
            max="100"
            step="0.1"
            value={s.percent ?? 10}
            onInput={(e) => {
              set({ percent: Number(inputValue(e)) });
            }}
          />
        </label>
      )}
    </>
  );
}

export function SamplingForm(props: {
  signal: Signal;
  s: Sampling;
  onChange: (s: Sampling) => void;
}): JSX.Element {
  const { signal, s } = props;
  const set: Set = (p) => {
    props.onChange({ ...s, ...p });
  };
  const f = { s, set };
  return (
    <div>
      <div class="section-title">
        Applied after the filter. Forwarding and stats always see 100%.
      </div>
      <div class="form-grid">
        <Probabilistic signal={signal} {...f} />
        <Field label="Max items / second" k="per_second" placeholder="no limit" {...f} />
        <Field label="Burst" k="burst" placeholder="= rate" {...f} />
        <Field label="Max per key" k="max_per_key" placeholder="no limit" {...f} />
        <Field label="Key field" k="key" placeholder={KEY_HINT[signal]} text {...f} />
        <Field label="Key window" k="window" placeholder="1m" text {...f} />
        <Field
          label="Max items per request"
          k="max_items_per_request"
          placeholder="no limit"
          {...f}
        />
      </div>
    </div>
  );
}
