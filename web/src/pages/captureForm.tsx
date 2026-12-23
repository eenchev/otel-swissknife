// Creating and editing a capture filter, with its sampling.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Check, CloseButton, ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import { ALL_OPS, cleanRules, cleanSampling, needsValue, opLabel, ruleValue } from "../lib/filters";
import { inputValue } from "../lib/hooks";
import type {
  AttrStats,
  CaptureInfo,
  CaptureSpec,
  Meta,
  Rule,
  Sampling,
  Signal,
} from "../lib/types";
import { SamplingForm } from "./sampling";
import { Select } from "../components/select";

type Group = "match" | "any";

function blank(signal: Signal): CaptureSpec {
  return {
    name: "",
    signal,
    match: [{ field: "", op: "eq", value: "" }],
    any: [],
    limits: { max_items: 1000 },
    sampling: {},
  };
}

// toSpec keeps only the fields the API takes from a capture's info.
function toSpec(c: CaptureInfo): CaptureSpec {
  return {
    id: c.id,
    name: c.name,
    signal: c.signal,
    match: c.match ?? [],
    any: c.any ?? [],
    limits: { ...c.limits },
    sampling: { ...c.sampling },
    persist: c.persist,
  };
}

function fieldOptions(meta: Meta | null, attrs: AttrStats | null): string[] {
  if (!meta) {
    return [];
  }
  return [
    ...meta.fields,
    ...(attrs?.resource ?? []).map((a) => "resource." + a.key),
    ...(attrs?.item ?? []).map((a) => "attributes." + a.key),
  ];
}

const FIXED_VALUES: Record<string, string[]> = {
  "status.code": ["UNSET", "OK", "ERROR"],
  error: ["true", "false"],
};
const TYPE_FIELDS = ["type", "kind", "metric.type", "severity"];

// valuesFor suggests values for a rule's field from what has been seen.
function valuesFor(field: string, meta: Meta | null, attrs: AttrStats | null): string[] {
  if (!attrs || !meta) {
    return [];
  }
  if (TYPE_FIELDS.includes(field)) {
    return meta.types;
  }
  const fixed = FIXED_VALUES[field];
  if (fixed) {
    return fixed;
  }
  const f = field === "service" ? "resource.service.name" : field;
  let found;
  if (f.startsWith("resource.")) {
    found = attrs.resource.find((x) => x.key === f.slice(9));
  } else if (f.startsWith("attributes.")) {
    found = attrs.item.find((x) => x.key === f.slice(11));
  }
  return found ? found.values.map((v) => v.key) : [];
}

interface RulesProps {
  group: Group;
  rules: Rule[];
  ops: string[];
  values: (field: string) => string[];
  onChange: (rules: Rule[]) => void;
}

function RuleRow(props: RulesProps & { r: Rule; i: number }): JSX.Element {
  const { r, i, group } = props;
  const setRule = (patch: Partial<Rule>): void => {
    props.onChange(props.rules.map((x, j) => (j === i ? { ...x, ...patch } : x)));
  };
  const list = `osk-vals-${group}${String(i)}`;
  return (
    <div class="rule">
      <input
        list="osk-fields"
        class="mono"
        aria-label="Field"
        placeholder="field, e.g. resource.service.name"
        value={r.field}
        onInput={(e) => {
          setRule({ field: inputValue(e) });
        }}
      />
      <Select
        aria-label="Operator"
        value={r.op}
        options={props.ops.map((o) => ({ value: o, label: opLabel(o) }))}
        onChange={(v) => {
          setRule({ op: v });
        }}
      />
      {needsValue(r.op) ? (
        <input
          list={list}
          class="mono"
          aria-label="Value"
          placeholder={r.op === "in" ? "a,b,c" : "value"}
          value={ruleValue(r)}
          onInput={(e) => {
            setRule({ value: inputValue(e), values: undefined });
          }}
        />
      ) : (
        <span />
      )}
      <datalist id={list}>
        {props.values(r.field).map((v) => (
          <option key={v} value={v} />
        ))}
      </datalist>
      <button
        class="ghost"
        title="Remove"
        onClick={() => {
          props.onChange(props.rules.filter((_, j) => j !== i));
        }}
      >
        ✕
      </button>
    </div>
  );
}

function Rules(props: RulesProps): JSX.Element {
  return (
    <div class="rules">
      {props.rules.map((r, i) => (
        <RuleRow key={i} {...props} r={r} i={i} />
      ))}
      <div>
        <button
          class="ghost flush-left"
          onClick={() => {
            props.onChange([...props.rules, { field: "", op: "eq", value: "" }]);
          }}
        >
          + condition
        </button>
      </div>
    </div>
  );
}

function useFormData(signal: Signal): [Meta | null, AttrStats | null] {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [attrs, setAttrs] = useState<AttrStats | null>(null);
  useEffect(() => {
    api<Meta>(`/meta/${signal}`).then(setMeta, () => undefined);
    api<AttrStats>(`/stats/${signal}/attributes`).then(setAttrs, () => undefined);
  }, [signal]);
  return [meta, attrs];
}

interface FormProps {
  signal: Signal;
  spec: CaptureInfo | null;
  onClose: () => void;
  onSaved: (info: CaptureInfo) => void;
}

// SamplingMore hides the sampling fields until you open them.
function SamplingMore(props: {
  signal: Signal;
  s: Sampling | undefined;
  onChange: (s: Sampling) => void;
}): JSX.Element {
  return (
    <details class="more" open={Object.keys(cleanSampling(props.s) ?? {}).length > 0}>
      <summary>Sampling (optional): keep only some of the matching items</summary>
      <SamplingForm signal={props.signal} s={props.s ?? {}} onChange={props.onChange} />
    </details>
  );
}

// fieldList is the fields of a rule for the hint, the attribute keys last.
export function fieldList(fields: string[] = []): string {
  return [...fields, "resource.<key>", "attributes.<key>", "scope.attributes.<key>"].join(", ");
}

export function CaptureForm({ signal, spec, onClose, onSaved }: FormProps): JSX.Element {
  const [meta, attrs] = useFormData(signal);
  const [form, setForm] = useState<CaptureSpec>(() => (spec ? toSpec(spec) : blank(signal)));
  const [error, setError] = useState<string | null>(null);
  const fields = fieldOptions(meta, attrs);
  const set = (patch: Partial<CaptureSpec>): void => {
    setForm({ ...form, ...patch });
  };
  const save = async (): Promise<void> => {
    setError(null);
    const body = { ...form, signal, match: cleanRules(form.match), any: cleanRules(form.any) };
    body.sampling = cleanSampling(form.sampling);
    try {
      const path = spec ? `/captures/${spec.id}` : "/captures";
      onSaved(await api<CaptureInfo>(path, { method: spec ? "PUT" : "POST", body }));
    } catch (e) {
      setError(message(e));
    }
  };
  const rules = (group: Group): JSX.Element => (
    <Rules
      group={group}
      rules={form[group]}
      ops={meta ? meta.ops : ALL_OPS}
      values={(f) => valuesFor(f, meta, attrs)}
      onChange={(r) => {
        set({ [group]: r });
      }}
    />
  );
  return (
    <div class="card">
      <div class="head">
        <h2>
          {spec ? "Edit capture" : "New capture filter"} · {signal}
        </h2>
        <CloseButton onClick={onClose} />
      </div>
      <datalist id="osk-fields">
        {fields.map((f) => (
          <option key={f} value={f} />
        ))}
      </datalist>
      <div class="stack">
        <FormTop form={form} set={set} canPersist={!!meta?.persist} />
        <div>
          <div class="section-title">All of these must match</div>
          {rules("match")}
        </div>
        <div>
          <div class="section-title">…and at least one of these (optional)</div>
          {rules("any")}
        </div>
        <SamplingMore
          signal={signal}
          s={form.sampling}
          onChange={(sampling) => {
            set({ sampling });
          }}
        />
        <div class="hint">
          Fields: {fieldList(meta?.fields)}. Leave all conditions empty to capture everything.
        </div>
        <ErrorBanner text={error} />
        <div class="inline">
          <button class="primary" onClick={() => void save()}>
            {spec ? "Save" : "Start capturing"}
          </button>
          <button onClick={onClose}>Cancel</button>
        </div>
      </div>
    </div>
  );
}

function FormTop({
  form,
  set,
  canPersist,
}: {
  form: CaptureSpec;
  set: (p: Partial<CaptureSpec>) => void;
  canPersist: boolean;
}): JSX.Element {
  const limits = form.limits;
  return (
    <>
      <div class="form-grid">
        <label class="field">
          Name
          <input
            value={form.name}
            placeholder="e.g. checkout errors"
            onInput={(e) => {
              set({ name: inputValue(e) });
            }}
          />
        </label>
        <label class="field">
          Keep at most (items)
          <input
            type="number"
            min="1"
            value={limits.max_items ?? 1000}
            onInput={(e) => {
              set({ limits: { ...limits, max_items: Number(inputValue(e)) } });
            }}
          />
        </label>
      </div>
      <div class="inline">
        <Check
          checked={!!limits.stop_when_full}
          onChange={(v) => {
            set({ limits: { ...limits, stop_when_full: v } });
          }}
        >
          stop when full (keep the first items instead of the newest)
        </Check>
        <Check
          checked={!!form.persist}
          disabled={!canPersist && !form.persist}
          onChange={(persist) => {
            set({ persist });
          }}
        >
          keep in the capture store after a restart
          {!canPersist && <span class="hint"> (needs a capture store: file, SQLite or S3)</span>}
        </Check>
      </div>
    </>
  );
}
