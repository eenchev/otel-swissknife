// Backend limits that the checks look for (on the Destinations stage of the
// Pipeline page): the proxy flags data over a limit before the backend
// rejects it. Empty or 0 turns a limit off.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { api } from "../lib/api";
import { inputValue } from "../lib/hooks";
import { openSimulation } from "../lib/simDraft";
import type { Limits } from "../lib/types";

interface Field {
  key: keyof Limits;
  label: string;
  bytes?: boolean;
}

const FIELDS: Field[] = [
  { key: "max_request_size", label: "Max request size", bytes: true },
  { key: "max_attribute_name_length", label: "Max attribute name (bytes)" },
  { key: "max_attribute_value_length", label: "Max attribute value (bytes)" },
  { key: "max_attributes", label: "Max attributes (resource, span, log)" },
  { key: "max_metric_labels", label: "Max data point attributes" },
  { key: "max_log_body_size", label: "Max log body size", bytes: true },
];

type Draft = Record<keyof Limits, string>;

function toDraft(l: Limits): Draft {
  const d = {} as Draft;
  for (const f of FIELDS) {
    const v = l[f.key];
    d[f.key] = v === undefined || v === 0 || v === "0" ? "" : String(v);
  }
  return d;
}

// toLimits sends sizes as text ("4MiB") and counts as numbers.
export function toLimits(d: Draft): Limits {
  const out: Limits = {};
  for (const f of FIELDS) {
    const v = d[f.key].trim();
    if (v === "") {
      continue;
    }
    (out as Record<string, string | number>)[f.key] = f.bytes ? v : Number(v);
  }
  return out;
}

export function LimitsForm(): JSX.Element {
  const [draft, setDraft] = useState<Draft | null>(null);
  const [msg, setMsg] = useState<{ error: boolean; text: string } | null>(null);
  useEffect(() => {
    api<Limits>("/limits").then(
      (l) => {
        setDraft(toDraft(l));
      },
      (e: unknown) => {
        setMsg({ error: true, text: String(e) });
      },
    );
  }, []);
  if (!draft) {
    return <div class="card">{msg?.text ?? "Loading limits…"}</div>;
  }
  const save = async (): Promise<void> => {
    try {
      setDraft(toDraft(await api<Limits>("/limits", { method: "PUT", body: toLimits(draft) })));
      setMsg({ error: false, text: "Limits applied to new data." });
    } catch (e) {
      setMsg({ error: true, text: String(e) });
    }
  };
  return (
    <div class="card">
      <div class="head">
        <h2>Backend limits</h2>
      </div>
      <div class="form-grid">
        {FIELDS.map((f) => (
          <label class="field" key={f.key}>
            {f.label}
            <input
              value={draft[f.key]}
              placeholder={f.bytes ? "off, e.g. 4MiB" : "off"}
              onInput={(e) => {
                setDraft({ ...draft, [f.key]: inputValue(e) });
              }}
            />
          </label>
        ))}
      </div>
      <div class="hint">
        Set the limits of your backend. The Checks lens of Insights shows data over a limit as
        “limit”. Empty turns a limit off. Save the config file in Settings to keep the limits.
      </div>
      {msg && (
        <div class={`banner ${msg.error ? "error" : ""}`} style={{ marginTop: "10px" }}>
          {msg.text}
        </div>
      )}
      <div class="inline" style={{ marginTop: "12px" }}>
        <button class="primary" onClick={() => void save()}>
          Apply
        </button>
        <button
          onClick={() => {
            openSimulation({ limits: toLimits(draft) });
          }}
        >
          Simulate this change
        </button>
      </div>
    </div>
  );
}
