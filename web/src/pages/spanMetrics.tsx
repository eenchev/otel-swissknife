// Span-metrics preview: the RED metrics (calls, errors, duration) that the
// Collector spanmetrics connector derives from captured spans, with the
// connector YAML for the chosen settings.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { captureOr } from "../components/capturePicker";
import { Help } from "../components/popover";
import { Check, ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import { fmtNum, splitList } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type {
  SpanMetricsResult,
  SpanMetricsSeries,
  SpanMetricsSettings,
} from "../lib/spanMetricsTypes";
import { toWindow, useCaptures, WindowPicker, type WindowForm } from "./captureDiff";
import { dimsValid, toDimensions, type DimRow } from "./spanMetricsDims";
import {
  ConnectorOptions,
  ExtraDimensions,
  SplitDimensions,
  MetricOptions,
  Result,
} from "./spanMetricsParts";
import { Select } from "../components/select";

export const DEFAULT_DIMENSIONS = [
  "service.name",
  "span.name",
  "span.kind",
  "status.code",
  "collector.instance.id",
];

export interface SettingsForm {
  namespace: string;
  type: "explicit" | "exponential";
  unit: "ms" | "s";
  buckets: string;
  maxSize: string;
  dimensions: DimRow[];
  exclude: string[];
  resourceKeys: string;
  callsDimensions: DimRow[];
  histogramDimensions: DimRow[];
  histogramOff: boolean;
  selfTime: boolean;
  events: boolean;
  eventDimensions: DimRow[];
  exemplars: boolean;
  exemplarsMax: string;
  scopes: string;
  cardinalityLimit: string;
  resourceAttrs: boolean;
  samplingMethod: boolean;
}

export const EMPTY_FORM: SettingsForm = {
  namespace: "",
  type: "explicit",
  unit: "ms",
  buckets: "",
  maxSize: "",
  dimensions: [],
  exclude: [],
  resourceKeys: "",
  callsDimensions: [],
  histogramDimensions: [],
  histogramOff: false,
  selfTime: false,
  events: false,
  eventDimensions: [],
  exemplars: false,
  exemplarsMax: "",
  scopes: "",
  cardinalityLimit: "",
  resourceAttrs: false,
  samplingMethod: false,
};

// toSettings makes the API settings from the form.
export function toSettings(f: SettingsForm): SpanMetricsSettings {
  const buckets = splitList(f.buckets, ",").map(Number);
  const maxSize = Number(f.maxSize);
  const max = f.exemplarsMax.trim() === "" ? undefined : Number(f.exemplarsMax);
  const limit = Number(f.cardinalityLimit);
  return {
    namespace: f.namespace.trim() === "" ? undefined : f.namespace.trim(),
    dimensions: toDimensions(f.dimensions),
    calls_dimensions: toDimensions(f.callsDimensions),
    events: { enabled: f.events, dimensions: toDimensions(f.eventDimensions) },
    exemplars: { enabled: f.exemplars, max_per_data_point: f.exemplars ? max : undefined },
    exclude_dimensions: f.exclude,
    resource_metrics_key_attributes: splitList(f.resourceKeys, ","),
    include_instrumentation_scope: splitList(f.scopes, ","),
    aggregation_cardinality_limit: limit > 0 ? limit : undefined,
    add_resource_attributes: f.resourceAttrs || undefined,
    enable_metrics_sampling_method: f.samplingMethod || undefined,
    histogram: {
      disable: f.histogramOff,
      self_time: f.selfTime,
      dimensions: toDimensions(f.histogramDimensions),
      type: f.type,
      unit: f.unit,
      buckets: f.type === "explicit" && buckets.length > 0 ? buckets : undefined,
      max_size: f.type === "exponential" && maxSize > 0 ? maxSize : undefined,
    },
  };
}

// bucketText lists the non-empty buckets of a series.
export function bucketText(res: { bounds?: number[] }, s: SpanMetricsSeries): string {
  const e = s.exponential;
  if (e) {
    return `scale ${String(e.scale)} · ${String(e.counts?.length ?? 0)} buckets · zero ${String(e.zero_count)}`;
  }
  const bounds = res.bounds ?? [];
  return (s.bucket_counts ?? [])
    .map((c, i) => [c, i < bounds.length ? `≤${fmtNum(bounds[i])}` : "+Inf"] as const)
    .filter(([c]) => c > 0)
    .map(([c, b]) => `${b}: ${fmtNum(c)}`)
    .join(" · ");
}

function Field(props: {
  label: string;
  value: string;
  placeholder?: string;
  onInput: (v: string) => void;
}): JSX.Element {
  return (
    <label class="field">
      {props.label}
      <input
        aria-label={props.label}
        value={props.value}
        placeholder={props.placeholder}
        onInput={(e) => {
          props.onInput(inputValue(e));
        }}
      />
    </label>
  );
}

function HistogramFields(props: {
  f: SettingsForm;
  set: (p: Partial<SettingsForm>) => void;
}): JSX.Element {
  const { f, set } = props;
  return (
    <>
      <label class="field">
        Histogram
        <Select
          aria-label="Histogram"
          value={f.type}
          options={[
            { value: "explicit", label: "explicit" },
            { value: "exponential", label: "exponential" },
          ]}
          onChange={(v) => {
            set({ type: v === "exponential" ? "exponential" : "explicit" });
          }}
        />
      </label>
      <label class="field">
        Unit
        <Select
          aria-label="Unit"
          value={f.unit}
          options={[
            { value: "ms", label: "ms" },
            { value: "s", label: "s" },
          ]}
          onChange={(v) => {
            set({ unit: v === "s" ? "s" : "ms" });
          }}
        />
      </label>
      {f.type === "explicit" ? (
        <Field
          label="Buckets"
          value={f.buckets}
          placeholder="the connector defaults, for example 5, 50, 500"
          onInput={(v) => {
            set({ buckets: v });
          }}
        />
      ) : (
        <Field
          label="Max size"
          value={f.maxSize}
          placeholder="160"
          onInput={(v) => {
            set({ maxSize: v });
          }}
        />
      )}
    </>
  );
}

// advancedSet tells if an Advanced field differs from its default: the
// Advanced section then opens.
export function advancedSet(f: SettingsForm): boolean {
  const e = EMPTY_FORM;
  return (
    f.namespace !== e.namespace ||
    f.resourceKeys !== e.resourceKeys ||
    f.scopes !== e.scopes ||
    f.cardinalityLimit !== e.cardinalityLimit ||
    f.type !== e.type ||
    f.unit !== e.unit ||
    f.buckets !== e.buckets ||
    f.maxSize !== e.maxSize ||
    f.callsDimensions.length > 0 ||
    f.histogramDimensions.length > 0 ||
    f.resourceAttrs ||
    f.samplingMethod
  );
}

function AdvancedFields(props: {
  f: SettingsForm;
  set: (p: Partial<SettingsForm>) => void;
}): JSX.Element {
  const { f, set } = props;
  return (
    <details class="advanced" open={advancedSet(f)}>
      <summary>Advanced: namespace, resource and scope keys, histogram, split dimensions</summary>
      <div class="stack mt-2">
        <div class="form-grid">
          <Field
            label="Namespace"
            value={f.namespace}
            placeholder="traces.span.metrics"
            onInput={(v) => {
              set({ namespace: v });
            }}
          />
          <Field
            label="Resource key attributes"
            value={f.resourceKeys}
            placeholder="all, or for example service.name, host.name"
            onInput={(v) => {
              set({ resourceKeys: v });
            }}
          />
          <Field
            label="Scope dimensions"
            value={f.scopes}
            placeholder="scope names, for example io.opentelemetry.jdbc"
            onInput={(v) => {
              set({ scopes: v });
            }}
          />
          <Field
            label="Cardinality limit"
            value={f.cardinalityLimit}
            placeholder="no limit"
            onInput={(v) => {
              set({ cardinalityLimit: v });
            }}
          />
        </div>
        <div class="form-grid">
          <HistogramFields f={f} set={set} />
        </div>
        <SplitDimensions f={f} set={set} />
        <ConnectorOptions f={f} set={set} />
      </div>
    </details>
  );
}

function SettingsFields(props: {
  f: SettingsForm;
  set: (p: Partial<SettingsForm>) => void;
}): JSX.Element {
  const { f, set } = props;
  return (
    <div class="stack">
      <div class="check-field">
        Default dimensions
        <div class="inline">
          {DEFAULT_DIMENSIONS.map((d) => (
            <Check
              key={d}
              checked={!f.exclude.includes(d)}
              onChange={(on) => {
                set({ exclude: on ? f.exclude.filter((x) => x !== d) : [...f.exclude, d] });
              }}
            >
              {d}
            </Check>
          ))}
        </div>
      </div>
      <ExtraDimensions f={f} set={set} />
      <MetricOptions f={f} set={set} />
      <AdvancedFields f={f} set={set} />
    </div>
  );
}

export function SpanMetrics(): JSX.Element {
  const captures = useCaptures("traces");
  const [picked, setWin] = useState<WindowForm>({ capture: "", from: "", to: "" });
  const win = { ...picked, capture: captureOr(picked.capture, "tail-traces", captures) };
  const [form, setForm] = useState<SettingsForm>(EMPTY_FORM);
  const [res, setRes] = useState<SpanMetricsResult | null>(null);
  const [err, setErr] = useState("");
  const set = (p: Partial<SettingsForm>): void => {
    setForm({ ...form, ...p });
  };
  const run = async (): Promise<void> => {
    try {
      setRes(
        await api<SpanMetricsResult>("/traces/spanmetrics", {
          method: "POST",
          body: { ...toWindow(win), settings: toSettings(form) },
        }),
      );
      setErr("");
    } catch (e) {
      setErr(message(e));
    }
  };
  const valid = dimsValid(
    form.dimensions,
    form.callsDimensions,
    form.histogramDimensions,
    form.events ? form.eventDimensions : [],
  );
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h2>
            Span metrics preview
            <Help doc="span-metrics.md">
              See the calls, durations, self time and events that the Collector spanmetrics
              connector (v0.167) makes from these spans. Any time uses all spans of the capture.
            </Help>
          </h2>
        </div>
        <div class="stack">
          <WindowPicker
            side="Spans"
            label="Spans"
            captures={captures}
            value={win}
            onChange={setWin}
          />
          <SettingsFields f={form} set={set} />
        </div>
        <div class="inline mt-3">
          <button class="primary" disabled={!valid} onClick={() => void run()}>
            Preview
          </button>
          {!valid && <span class="muted">Correct the marked dimensions first.</span>}
        </div>
        <ErrorBanner text={err} />
      </div>
      {res && <Result res={res} />}
    </div>
  );
}
