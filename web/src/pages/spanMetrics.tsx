// Span-metrics preview: the RED metrics (calls, errors, duration) that the
// Collector spanmetrics connector derives from captured spans, with the
// connector YAML for the chosen settings.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Check, ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import { fmtNum, splitList } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type {
  SpanMetricsDimension,
  SpanMetricsResult,
  SpanMetricsSeries,
  SpanMetricsSettings,
} from "../lib/spanMetricsTypes";
import { toWindow, useCaptures, WindowPicker, type WindowForm } from "./captureDiff";
import { Select } from "../components/select";

export const DEFAULT_DIMENSIONS = ["service.name", "span.name", "span.kind", "status.code"];

export interface SettingsForm {
  namespace: string;
  type: "explicit" | "exponential";
  unit: "ms" | "s";
  buckets: string;
  maxSize: string;
  dimensions: string;
  exclude: string[];
  resourceKeys: string;
}

const EMPTY_FORM: SettingsForm = {
  namespace: "",
  type: "explicit",
  unit: "ms",
  buckets: "",
  maxSize: "",
  dimensions: "",
  exclude: [],
  resourceKeys: "",
};

// parseDimensions reads one dimension per line: "name" or "name=default".
export function parseDimensions(text: string): SpanMetricsDimension[] {
  return splitList(text, "\n").map((line) => {
    const i = line.indexOf("=");
    if (i < 0) {
      return { name: line };
    }
    return { name: line.slice(0, i).trim(), default: line.slice(i + 1).trim() };
  });
}

// toSettings makes the API settings from the form.
export function toSettings(f: SettingsForm): SpanMetricsSettings {
  const buckets = splitList(f.buckets, ",").map(Number);
  const maxSize = Number(f.maxSize);
  return {
    namespace: f.namespace.trim() === "" ? undefined : f.namespace.trim(),
    dimensions: parseDimensions(f.dimensions),
    exclude_dimensions: f.exclude,
    resource_metrics_key_attributes: splitList(f.resourceKeys, ","),
    histogram: {
      type: f.type,
      unit: f.unit,
      buckets: f.type === "explicit" && buckets.length > 0 ? buckets : undefined,
      max_size: f.type === "exponential" && maxSize > 0 ? maxSize : undefined,
    },
  };
}

// bucketText lists the non-empty buckets of a series.
export function bucketText(res: SpanMetricsResult, s: SpanMetricsSeries): string {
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

function SettingsFields(props: {
  f: SettingsForm;
  set: (p: Partial<SettingsForm>) => void;
}): JSX.Element {
  const { f, set } = props;
  return (
    <div class="stack">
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
      </div>
      <div class="form-grid">
        <HistogramFields f={f} set={set} />
      </div>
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
      <label class="field">
        Extra dimensions: one per line, name or name=default
        <textarea
          aria-label="Extra dimensions"
          rows={3}
          value={f.dimensions}
          placeholder={"http.route\ndeployment.environment=unknown"}
          onInput={(e) => {
            set({ dimensions: inputValue(e) });
          }}
        />
      </label>
    </div>
  );
}

function SeriesTable({ res }: { res: SpanMetricsResult }): JSX.Element {
  const u = res.unit;
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          {fmtNum(res.series_count)} series · {fmtNum(res.time_series)} time series per metric
        </h2>
      </div>
      {res.series.length === 0 ? (
        <div class="empty">No spans in this capture or time window.</div>
      ) : (
        <table>
          <thead>
            <tr>
              {res.dimensions.map((d) => (
                <th key={d}>{d}</th>
              ))}
              <th class="num">Calls</th>
              <th class="num">Errors</th>
              <th class="num">Error rate</th>
              <th class="num">p50 ({u})</th>
              <th class="num">p95 ({u})</th>
              <th class="num">p99 ({u})</th>
              <th>Buckets</th>
            </tr>
          </thead>
          <tbody>
            {res.series.map((s) => (
              <tr key={JSON.stringify(s.values)}>
                {s.values.map((v, i) => (
                  <td key={res.dimensions[i]} class="mono trunc" title={v ?? "not set"}>
                    {v ?? "–"}
                  </td>
                ))}
                <td class="num">{fmtNum(s.calls)}</td>
                <td class="num">{fmtNum(s.errors)}</td>
                <td class="num">{(s.error_rate * 100).toFixed(1)}%</td>
                <td class="num">{fmtNum(s.p50)}</td>
                <td class="num">{fmtNum(s.p95)}</td>
                <td class="num">{fmtNum(s.p99)}</td>
                <td class="small">{bucketText(res, s)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

function Result({ res }: { res: SpanMetricsResult }): JSX.Element {
  return (
    <>
      <div class="hint">
        {fmtNum(res.spans)} spans · {fmtNum(res.calls)} calls · {fmtNum(res.errors)} errors ·
        metrics <span class="mono">{res.calls_metric}</span> and{" "}
        <span class="mono">{res.duration_metric}</span> ({res.histogram_type}, {res.unit})
        {res.truncated && ` · Only the first ${String(res.series.length)} series are shown.`}
      </div>
      {(res.warnings ?? []).map((w) => (
        <div class="banner" key={w}>
          {w}
        </div>
      ))}
      <SeriesTable res={res} />
      <div class="card">
        <div class="head">
          <h2>Connector config</h2>
        </div>
        <pre class="json">{res.yaml}</pre>
      </div>
    </>
  );
}

export function SpanMetrics(): JSX.Element {
  const captures = useCaptures("traces");
  const [win, setWin] = useState<WindowForm>({ capture: "tail-traces", from: "", to: "" });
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
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h2>
            Span metrics preview
            <Help doc="span-metrics.md">
              See the calls, errors and durations that the Collector spanmetrics connector makes
              from these spans. Any time uses all spans of the capture.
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
        <div class="inline" style={{ marginTop: "12px" }}>
          <button class="primary" onClick={() => void run()}>
            Preview
          </button>
        </div>
        <ErrorBanner text={err} />
      </div>
      {res && <Result res={res} />}
    </div>
  );
}
