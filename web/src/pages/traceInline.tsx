// The trace of an item inside the detail panel: a compact waterfall with the
// item's span selected, or the service map of the trace. Click a span to see
// its fields. Escape goes back.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { ErrorBanner, Loading, Seg } from "../components/ui";
import { api } from "../lib/api";
import { overlayOpen } from "../lib/focus";
import { fmtMs } from "../lib/format";
import { usePoll } from "../lib/hooks";
import { buildTrace, serviceGraph } from "../lib/trace";
import type { CapturedItem } from "../lib/types";
import { ServiceMap } from "./serviceMap";
import { Logs, Row, SpanDetail, signalHref, traceHref } from "./trace";

type Shape = "waterfall" | "map";

const SHAPES: readonly (readonly [Shape, string])[] = [
  ["waterfall", "Waterfall"],
  ["map", "Service map"],
];

export function TraceInline(props: {
  traceId: string;
  spanId?: string;
  onBack: () => void;
}): JSX.Element {
  const { traceId, onBack } = props;
  const [open, setOpen] = useState<string | undefined>(props.spanId);
  const [shape, setShape] = useState<Shape>("waterfall");
  useEffect(() => {
    setOpen(props.spanId);
  }, [props.spanId]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === "Escape" && !overlayOpen()) {
        // The capture phase runs first, so the detail pane stays open.
        e.preventDefault();
        onBack();
      }
    };
    addEventListener("keydown", onKey, true);
    return () => {
      removeEventListener("keydown", onKey, true);
    };
  }, [onBack]);
  const [data, err] = usePoll(
    () => api<{ items: CapturedItem[] }>("/traces/" + encodeURIComponent(traceId)),
    [traceId],
    5000,
  );
  if (!data) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const t = buildTrace(data.items);
  const sel = t.rows.find((s) => s.id === open);
  return (
    <div class="stack" style={{ marginTop: "10px" }}>
      <div class="spread">
        <span class="hint">
          {t.rows.length} {t.rows.length === 1 ? "span" : "spans"} · {fmtMs(t.total)}
          {t.services.length > 0 && " · " + t.services.join(", ")}
        </span>
        <span class="inline">
          <Seg options={SHAPES} value={shape} onChange={setShape} label="Trace view" />
          <a href={traceHref(traceId, open)}>Full trace page</a>
        </span>
      </div>
      {t.rows.length > 0 && shape === "map" && (
        <ServiceMap g={serviceGraph(t.rows)} selected={sel?.r.service} />
      )}
      {t.rows.length === 0 && <div class="empty">No spans of this trace are captured.</div>}
      {t.rows.length > 0 && shape === "waterfall" && (
        <div class="waterfall">
          {t.rows.map((s) => (
            <Row
              key={s.id}
              s={s}
              total={t.total}
              open={s.id === open}
              onOpen={() => {
                setOpen(s.id);
              }}
            />
          ))}
        </div>
      )}
      {sel && <SpanDetail r={sel.r} logs={t.logs.filter((l) => l.item.span_id === sel.id)} />}
    </div>
  );
}

// TraceLogs are the logs of a trace inside the detail panel. Click a log
// record to see its span in the trace view.
export function TraceLogs(props: { traceId: string; onSpan: (id: string) => void }): JSX.Element {
  const { traceId } = props;
  const [data, err] = usePoll(
    () => api<{ items: CapturedItem[] }>("/traces/" + encodeURIComponent(traceId)),
    [traceId],
    5000,
  );
  if (!data) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const t = buildTrace(data.items);
  return (
    <div class="stack" style={{ marginTop: "10px" }}>
      <div class="spread">
        <span class="hint">Click a log record to see its span.</span>
        <a href={signalHref("logs", traceId)}>Open in Logs</a>
      </div>
      {t.logs.length === 0 ? (
        <div class="empty">No logs of this trace are captured.</div>
      ) : (
        <Logs
          t={t}
          select={(id) => {
            if (id) {
              props.onSpan(id);
            }
          }}
        />
      )}
    </div>
  );
}
