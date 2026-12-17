// Collector lint: paste an OpenTelemetry Collector config and see what is
// wrong (red) or deprecated (yellow), as you type.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { LintEditor, type Mark } from "../components/lintEditor";
import { ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import { useDebounced } from "../lib/hooks";

export const KEY = "osk.collector-lint";

export const EXAMPLE = `receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
processors:
  batch:
  transform:
    trace_statements:
      - set(span.attributes["env"], "prod")
      - set(span.attributes["team"], Upper())
exporters:
  logging:
  otlp:
    endpoint: $BACKEND
service:
  pipelines:
    traces:
      receivers: [otlp]
      processors: [batch, transform]
      exporters: [otlp, logging]
`;

export function counts(marks: Mark[]): string {
  const e = marks.filter((m) => m.severity === "error").length;
  const w = marks.length - e;
  if (marks.length === 0) {
    return "No problems found.";
  }
  return `${String(e)} error${e === 1 ? "" : "s"}, ${String(w)} warning${w === 1 ? "" : "s"}.`;
}

export function CollectorLint(): JSX.Element {
  const [text, setText] = useState(() => localStorage.getItem(KEY) ?? EXAMPLE);
  const [marks, setMarks] = useState<Mark[]>([]);
  const [err, setErr] = useState<string | null>(null);
  const src = useDebounced(text, 300);
  useEffect(() => {
    localStorage.setItem(KEY, src);
    let stale = false;
    api<{ diagnostics: Mark[] }>("/lint/collector", { method: "POST", body: { config: src } })
      .then((r) => {
        if (!stale) {
          setMarks(r.diagnostics);
          setErr(null);
        }
      })
      .catch((e: unknown) => {
        setErr(message(e));
      });
    return () => {
      stale = true;
    };
  }, [src]);
  return (
    <div class="card stack">
      <div class="spread">
        <div>
          <h3>Collector config lint</h3>
          <div class="hint">
            Paste an OpenTelemetry Collector config. Red: the Collector refuses it, or it is wrong.
            Yellow: deprecated or removed syntax, or a likely mistake. Point at an underline to read
            the message.
          </div>
        </div>
        <button
          onClick={() => {
            setText(EXAMPLE);
          }}
        >
          Load example
        </button>
      </div>
      <ErrorBanner text={err} />
      <div class="hint">{counts(marks)}</div>
      <LintEditor lang="yaml" value={text} onInput={setText} marks={marks} />
    </div>
  );
}
