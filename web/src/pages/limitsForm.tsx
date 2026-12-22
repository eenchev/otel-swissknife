// Backend limits that the checks look for (on the Destinations stage of the
// Pipeline page): the proxy flags data over a limit before the backend
// rejects it. Empty or 0 turns a limit off.
import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { Managed } from "../components/managed";
import { Loading } from "../components/ui";
import { api, message } from "../lib/api";
import { hashQuery, inputValue } from "../lib/hooks";
import { openSimulation } from "../lib/simDraft";
import type { Limits } from "../lib/types";
import { useMainPublish } from "./clusterPublish";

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
  { key: "max_metric_series", label: "Max series of a metric (1 hour)" },
  { key: "max_attribute_values", label: "Max values of a metric attribute (1 hour)" },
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
  const card = useRef<HTMLDivElement>(null);
  const loaded = draft !== null;
  // The link of the Checks lens (show=limits) scrolls to this form.
  useEffect(() => {
    if (loaded && hashQuery().get("show") === "limits") {
      card.current?.scrollIntoView({ block: "start", behavior: "smooth" });
      card.current?.querySelector("input")?.focus({ preventScroll: true });
    }
  }, [loaded]);
  useEffect(() => {
    api<Limits>("/limits").then(
      (l) => {
        setDraft(toDraft(l));
      },
      (e: unknown) => {
        setMsg({ error: true, text: message(e) });
      },
    );
  }, []);
  const pub = useMainPublish("limits");
  if (!draft) {
    return <div class="card">{msg ? msg.text : <Loading />}</div>;
  }
  const save = async (): Promise<void> => {
    try {
      if (pub.main) {
        const err = await pub.publish(toLimits(draft));
        setMsg(err ? { error: true, text: err } : null);
        return;
      }
      setDraft(toDraft(await api<Limits>("/limits", { method: "PUT", body: toLimits(draft) })));
      setMsg({ error: false, text: "Limits applied to new data." });
    } catch (e) {
      setMsg({ error: true, text: message(e) });
    }
  };
  return (
    <div class="card" id="backend-limits" ref={card}>
      <div class="head">
        <h2>Backend limits</h2>
      </div>
      <Managed section="limits">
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
        <div class="hint mt-2">
          Set the limits of your backend. The Checks lens of Insights shows data over a limit as
          “limit”. Empty turns a limit off.
        </div>
        {msg && <div class={`banner mt-3 ${msg.error ? "error" : ""}`}>{msg.text}</div>}
        {pub.view}
        <div class="inline mt-3">
          <button class="primary" disabled={pub.busy} onClick={() => void save()}>
            {pub.main ? "Publish to analyzers" : "Apply"}
          </button>
          <button
            onClick={() => {
              openSimulation({ limits: toLimits(draft) });
            }}
          >
            Simulate this change
          </button>
        </div>
      </Managed>
    </div>
  );
}
