// Parts of the span-metrics preview: the dimension lists, the metric
// options, and the result tables of the calls, duration, self-time and
// events metrics.
import type { JSX } from "preact";

import { Check, scrollRegion } from "../components/ui";
import { fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type {
  SpanMetricsResult,
  SpanMetricsSeries,
  SpanMetricsTable,
} from "../lib/spanMetricsTypes";
import { bucketText, type SettingsForm } from "./spanMetrics";
import { DimRows } from "./spanMetricsDims";
import { traceHref } from "./trace";

type Set = (p: Partial<SettingsForm>) => void;

export function ExtraDimensions({ f, set }: { f: SettingsForm; set: Set }): JSX.Element {
  return (
    <DimRows
      label="Extra dimensions"
      rows={f.dimensions}
      keyPlaceholder="http.route, or a glob such as k8s.*.name"
      onChange={(rows) => {
        set({ dimensions: rows });
      }}
    />
  );
}

// SplitDimensions are the dimensions of the calls or the duration only.
export function SplitDimensions({ f, set }: { f: SettingsForm; set: Set }): JSX.Element {
  return (
    <>
      <DimRows
        label="Calls only"
        rows={f.callsDimensions}
        keyPlaceholder="http.request.method"
        onChange={(rows) => {
          set({ callsDimensions: rows });
        }}
      />
      <DimRows
        label="Duration only"
        rows={f.histogramDimensions}
        keyPlaceholder="db.system.name"
        onChange={(rows) => {
          set({ histogramDimensions: rows });
        }}
      />
    </>
  );
}

// ConnectorOptions are the on/off options that change the attributes.
export function ConnectorOptions({ f, set }: { f: SettingsForm; set: Set }): JSX.Element {
  return (
    <div class="check-field">
      Options
      <div class="inline">
        <Check
          checked={f.samplingMethod}
          onChange={(on) => {
            set({ samplingMethod: on });
          }}
        >
          sampling.method
        </Check>
        <Check
          checked={f.resourceAttrs}
          onChange={(on) => {
            set({ resourceAttrs: on });
          }}
        >
          resource attributes
        </Check>
      </div>
    </div>
  );
}

export function MetricOptions({ f, set }: { f: SettingsForm; set: Set }): JSX.Element {
  return (
    <>
      <div class="check-field">
        Metrics
        <div class="inline">
          <Check
            checked={!f.histogramOff}
            onChange={(on) => {
              set({ histogramOff: !on });
            }}
          >
            duration
          </Check>
          <Check
            checked={f.selfTime}
            onChange={(on) => {
              set({ selfTime: on });
            }}
          >
            self time
          </Check>
          <Check
            checked={f.events}
            onChange={(on) => {
              set({ events: on });
            }}
          >
            events
          </Check>
          <Check
            checked={f.exemplars}
            onChange={(on) => {
              set({ exemplars: on });
            }}
          >
            exemplars
          </Check>
        </div>
      </div>
      {(f.events || f.exemplars) && (
        <div class="form-grid">
          {f.events && (
            <DimRows
              label="Event dimensions"
              rows={f.eventDimensions}
              keyPlaceholder="exception.type"
              onChange={(rows) => {
                set({ eventDimensions: rows });
              }}
            />
          )}
          {f.exemplars && (
            <label class="field">
              Exemplars per data point
              <input
                aria-label="Exemplars per data point"
                type="number"
                min="0"
                placeholder="5"
                value={f.exemplarsMax}
                onInput={(e) => {
                  set({ exemplarsMax: inputValue(e) });
                }}
              />
            </label>
          )}
        </div>
      )}
    </>
  );
}

function Exemplars({ s }: { s: SpanMetricsSeries }): JSX.Element | null {
  if (!s.exemplars?.length) {
    return null;
  }
  return (
    <>
      {s.exemplars.map((e) => (
        <a
          key={e.span_id}
          class="mono"
          href={traceHref(e.trace_id, e.span_id)}
          title="Open the trace"
        >
          {e.trace_id.slice(0, 8)}{" "}
        </a>
      ))}
    </>
  );
}

// DimCells are the dimension values of a row; the overflow series has
// one cell over all dimension columns.
function DimCells({ dims, s }: { dims: string[]; s: SpanMetricsSeries }): JSX.Element {
  if (s.overflow) {
    return (
      <td colSpan={dims.length} class="mono" title="over the cardinality limit">
        otel.metric.overflow=true · over the cardinality limit
      </td>
    );
  }
  return (
    <>
      {s.values.map((v, i) => (
        <td key={dims[i]} class="mono trunc" title={v ?? "not set"}>
          {v ?? "–"}
        </td>
      ))}
    </>
  );
}

function SeriesTable(props: {
  t: SpanMetricsTable;
  bounds?: number[];
  unit: string;
  hist: boolean;
  title: string;
}): JSX.Element {
  const { t, unit: u, hist } = props;
  const ex = t.series.some((s) => (s.exemplars?.length ?? 0) > 0);
  return (
    <div class="card flush">
      <div class="head">
        <h2>
          <span class="mono">{t.metric}</span> · {fmtNum(t.series_count)} series ·{" "}
          {fmtNum(t.time_series)} time series
        </h2>
        <div class="head-tools hint">{props.title}</div>
      </div>
      {t.series.length === 0 ? (
        <div class="empty">No spans in this capture or time window.</div>
      ) : (
        <div
          class="table-wrap"
          style={{ maxHeight: "480px", overflow: "auto" }}
          {...scrollRegion(t.metric)}
        >
          <table>
            <thead>
              <tr>
                {t.dimensions.map((d) => (
                  <th key={d}>{d}</th>
                ))}
                <th class="num">{t.metric.endsWith(".events") ? "Events" : "Calls"}</th>
                <th class="num">Errors</th>
                <th class="num">Error rate</th>
                {hist && (
                  <>
                    <th class="num">p50 ({u})</th>
                    <th class="num">p95 ({u})</th>
                    <th class="num">p99 ({u})</th>
                    <th>Buckets</th>
                  </>
                )}
                {ex && <th>Exemplars</th>}
              </tr>
            </thead>
            <tbody>
              {t.series.map((s) => (
                <tr key={JSON.stringify(s.values)}>
                  <DimCells dims={t.dimensions} s={s} />
                  <td class="num">{fmtNum(s.calls)}</td>
                  <td class="num">{fmtNum(s.errors)}</td>
                  <td class="num">{(s.error_rate * 100).toFixed(1)}%</td>
                  {hist && (
                    <>
                      <td class="num">{fmtNum(s.p50)}</td>
                      <td class="num">{fmtNum(s.p95)}</td>
                      <td class="num">{fmtNum(s.p99)}</td>
                      <td class="small nowrap">{bucketText({ bounds: props.bounds }, s)}</td>
                    </>
                  )}
                  {ex && (
                    <td class="small">
                      <Exemplars s={s} />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function Summary({ res }: { res: SpanMetricsResult }): JSX.Element {
  return (
    <div class="hint">
      {fmtNum(res.spans)} spans · {fmtNum(res.calls)} calls · {fmtNum(res.errors)} errors
      {res.duration_metric && ` · duration ${res.histogram_type} in ${res.unit}`}
      {res.truncated && ` · Only the first ${String(res.series.length)} series are shown.`}
    </div>
  );
}

export function Result({ res }: { res: SpanMetricsResult }): JSX.Element {
  const shared = !!res.duration_metric && !res.duration;
  const calls: SpanMetricsTable = {
    metric: res.calls_metric,
    dimensions: res.dimensions,
    series_count: res.series_count,
    time_series: res.time_series,
    series: res.series,
  };
  const more = [
    { t: res.duration, title: "duration histogram", hist: true },
    { t: res.self_time, title: "self time: the duration without the children", hist: true },
    { t: res.events, title: "span events", hist: false },
  ];
  return (
    <>
      <Summary res={res} />
      {(res.warnings ?? []).map((w) => (
        <div class="banner" key={w}>
          {w}
        </div>
      ))}
      <SeriesTable
        t={calls}
        bounds={res.bounds}
        unit={res.unit}
        hist={shared}
        title={
          shared ? `calls, and ${res.duration_metric ?? ""} with the same dimensions` : "calls"
        }
      />
      {more.map(
        (m) =>
          m.t && (
            <SeriesTable
              key={m.t.metric}
              t={m.t}
              bounds={res.bounds}
              unit={res.unit}
              hist={m.hist}
              title={m.title}
            />
          ),
      )}
      <div class="card">
        <div class="head">
          <h2>Connector config</h2>
        </div>
        <pre class="json">{res.yaml}</pre>
      </div>
    </>
  );
}
