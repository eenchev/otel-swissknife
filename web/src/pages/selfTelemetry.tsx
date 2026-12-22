// The own logs and OTLP export: the log level, and the switches and the
// interval of the own OTLP export. Changes apply at once. The export
// targets come from the config file only, so the card only shows them.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Select } from "../components/select";
import { Managed } from "../components/managed";
import { ErrorBanner, Loading } from "../components/ui";
import { type OwnProps, useOwn } from "./ownSettings";

interface Target {
  endpoint: string;
  protocol: string;
}

export interface SelfTelemetry {
  log_level: string;
  logs_export: boolean;
  metrics_export: boolean;
  metrics_interval: string;
  log_format: string;
  metrics_path?: string;
  logs_otlp?: Target | null;
  metrics_otlp?: Target | null;
}

const LEVELS = ["debug", "info", "warn", "error"].map((l) => ({ value: l, label: l }));
const FORMATS = [
  { value: "text", label: "text" },
  { value: "json", label: "JSON" },
];
const UNIT_S: Record<string, number> = { ms: 0.001, s: 1, m: 60, h: 3600 };

/** intervalError gives why an interval such as 30s or 1m30s is bad, or "". */
export function intervalError(text: string): string {
  const s = text.trim();
  if (!/^(\d+(\.\d+)?(ms|s|m|h))+$/.test(s)) {
    return "Use a duration such as 30s, 1m or 1m30s.";
  }
  let sec = 0;
  for (const m of s.matchAll(/(\d+(?:\.\d+)?)(ms|s|m|h)/g)) {
    sec += Number(m[1]) * (UNIT_S[m[2] ?? "s"] ?? 1);
  }
  return sec < 1 || sec > 3600 ? "The interval must be from 1s to 1h." : "";
}

function TargetHint({ t, keyName }: { t?: Target | null; keyName: string }): JSX.Element {
  return t ? (
    <span class="hint wrap-anywhere">
      to <span class="mono">{t.endpoint}</span> ({t.protocol}). Set in the config file.
    </span>
  ) : (
    <span class="hint">
      Off: the config has no <span class="mono">{keyName}</span>.
    </span>
  );
}

function LogFields(props: {
  data: SelfTelemetry;
  put: (body: Partial<SelfTelemetry>) => void;
}): JSX.Element {
  const { data, put } = props;
  return (
    <div class="inline no-wrap log-fields">
      <div class="field">
        Log level
        <div class="inline">
          <Select
            aria-label="Log level"
            value={data.log_level}
            options={LEVELS}
            onChange={(v) => {
              put({ log_level: v });
            }}
          />
        </div>
      </div>
      <div class="field">
        Console format
        <div class="inline">
          <Select
            aria-label="Console format"
            value={data.log_format || "text"}
            options={FORMATS}
            onChange={(v) => {
              put({ log_format: v });
            }}
          />
        </div>
      </div>
    </div>
  );
}

function IntervalField(props: {
  data: SelfTelemetry;
  put: (body: Partial<SelfTelemetry>) => void;
}): JSX.Element {
  const { data, put } = props;
  const saved = data.metrics_interval;
  // draft is the text while it differs from the saved interval.
  const [draft, setDraft] = useState<string | null>(null);
  const interval = draft ?? saved;
  const ivErr = intervalError(interval);
  return (
    <div class="field">
      Push interval
      <div class="inline">
        <input
          class="mono interval-input"
          aria-label="Push interval"
          aria-invalid={ivErr === "" ? undefined : true}
          aria-describedby={ivErr === "" ? undefined : "push-interval-err"}
          disabled={!data.metrics_otlp}
          value={interval}
          onInput={(e) => {
            setDraft(e.currentTarget.value);
          }}
        />
        <button
          class="primary"
          disabled={!data.metrics_otlp || ivErr !== "" || interval.trim() === saved}
          onClick={() => {
            put({ metrics_interval: interval.trim() });
          }}
        >
          Set interval
        </button>
      </div>
      {ivErr !== "" && (
        <span id="push-interval-err" class="dim-err">
          {ivErr}
        </span>
      )}
    </div>
  );
}

export function SelfTelemetryCard(props: OwnProps): JSX.Element {
  const { data, err, error, put } = useOwn<SelfTelemetry>("/self-telemetry", props);
  if (!data) {
    return <div class="card">{err ? <ErrorBanner text={err} /> : <Loading />}</div>;
  }
  return (
    <div class="card">
      <div class="head">
        <h2>
          Own logs and OTLP export
          <Help doc="operations.md">
            The log level of the proxy, and the OTLP export of its own logs and metrics. A change
            applies at once. The export targets and the /metrics path come from the config file and
            the flags only. Save the config to keep the changes.
          </Help>
        </h2>
      </div>
      <Managed section="telemetry" class="stack">
        <LogFields data={data} put={put} />
        <label class="check group-row">
          <input
            type="checkbox"
            role="switch"
            class="switch"
            checked={data.logs_export && !!data.logs_otlp}
            disabled={!data.logs_otlp}
            onChange={(e) => {
              put({ logs_export: e.currentTarget.checked });
            }}
          />{" "}
          Send the own logs over OTLP{" "}
          <TargetHint t={data.logs_otlp} keyName="telemetry.logs.otlp" />
        </label>
        <label class="check group-row">
          <input
            type="checkbox"
            role="switch"
            class="switch"
            checked={data.metrics_export && !!data.metrics_otlp}
            disabled={!data.metrics_otlp}
            onChange={(e) => {
              put({ metrics_export: e.currentTarget.checked });
            }}
          />{" "}
          Push the own metrics over OTLP{" "}
          <TargetHint t={data.metrics_otlp} keyName="telemetry.metrics.otlp" />
        </label>
        <IntervalField data={data} put={put} />
        {data.metrics_path ? (
          <span class="hint">
            Prometheus endpoint{" "}
            {props.instance ? (
              <span class="mono">{data.metrics_path}</span>
            ) : (
              <>
                <a class="mono" href={data.metrics_path} target="_blank" rel="noreferrer">
                  {data.metrics_path}
                </a>{" "}
                on the UI port
              </>
            )}
            . Set in the config file.
          </span>
        ) : null}
      </Managed>
      <ErrorBanner text={error} />
    </div>
  );
}
