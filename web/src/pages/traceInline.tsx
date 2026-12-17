// The trace of an item inside the detail panel: a compact waterfall with the
// item's span selected. Click a span to see its fields. Escape goes back.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { ErrorBanner, Loading } from "../components/ui";
import { api } from "../lib/api";
import { overlayOpen } from "../lib/focus";
import { fmtMs } from "../lib/format";
import { usePoll } from "../lib/hooks";
import { buildTrace } from "../lib/trace";
import type { CapturedItem } from "../lib/types";
import { Row, SpanDetail, traceHref } from "./trace";

export function TraceInline(props: {
  traceId: string;
  spanId?: string;
  onBack: () => void;
}): JSX.Element {
  const { traceId, onBack } = props;
  const [open, setOpen] = useState<string | undefined>(props.spanId);
  useEffect(() => {
    setOpen(props.spanId);
  }, [props.spanId]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === "Escape" && !overlayOpen()) {
        onBack();
      }
    };
    addEventListener("keydown", onKey);
    return () => {
      removeEventListener("keydown", onKey);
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
        <a href={traceHref(traceId, open)}>Full trace page</a>
      </div>
      {t.rows.length === 0 ? (
        <div class="empty">No spans of this trace are captured.</div>
      ) : (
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
