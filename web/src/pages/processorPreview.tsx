// Test a draft chain on captured items before applying it.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { inputValue, usePoll } from "../lib/hooks";
import type { PreviewItem, PreviewResult, Processor } from "../lib/processors";
import { attrChanges, changed, clean, summary } from "../lib/processors";
import { SIGNALS, SIGNAL_TITLES, type CaptureInfo, type Signal } from "../lib/types";

function itemName(it: PreviewItem["before"]): string {
  const n = it.item.name ?? it.item.body ?? "";
  return typeof n === "string" ? n : JSON.stringify(n);
}

function show(v: unknown): string {
  const s = typeof v === "string" ? v : JSON.stringify(v);
  return s.length > 40 ? s.slice(0, 39) + "…" : s;
}

// Changes shows the attributes that the draft added (+), changed (~) or
// removed (−).
function Changes({ it }: { it: PreviewItem }): JSX.Element {
  const ch = attrChanges(it);
  if (!it.after) {
    return <span class="hint">–</span>;
  }
  if (ch.length === 0) {
    return <span class="hint">no attribute changes</span>;
  }
  return (
    <span class="chips">
      {ch.map((c) => {
        if (c.after === undefined) {
          return (
            <span key={c.key} class="chip del mono" title={`removed ${c.key}=${show(c.before)}`}>
              − {c.key}
            </span>
          );
        }
        const sign = c.before === undefined ? "+" : "~";
        return (
          <span
            key={c.key}
            class={"chip mono " + (sign === "+" ? "add" : "mod")}
            title={c.before === undefined ? "added" : `was ${show(c.before)}`}
          >
            {sign} {c.key}={show(c.after)}
          </span>
        );
      })}
    </span>
  );
}

function Row({ it }: { it: PreviewItem }): JSX.Element {
  const diff = changed(it);
  let result: JSX.Element;
  if (it.error) {
    result = <Pill state="error">{it.error}</Pill>;
  } else if (it.dropped) {
    result = <Pill state="warn">dropped</Pill>;
  } else if (diff.length === 0) {
    result = <span class="hint">unchanged</span>;
  } else {
    result = <Pill state="ok">changed: {diff.join(", ")}</Pill>;
  }
  return (
    <tr>
      <td class="num">{it.seq}</td>
      <td class="mono trunc">{itemName(it.before)}</td>
      <td>{result}</td>
      <td class="small">
        <Changes it={it} />
      </td>
    </tr>
  );
}

function Controls(props: {
  signal: Signal;
  setSignal: (s: Signal) => void;
  capture: string;
  setCapture: (c: string) => void;
  run: () => void;
}): JSX.Element {
  const [caps] = usePoll(() => api<{ captures: CaptureInfo[] }>("/captures"), [], 0, false);
  const mine = (caps?.captures ?? []).filter((c) => c.signal === props.signal && !c.tail);
  return (
    <div class="head">
      <h3>Test on captured items</h3>
      <span class="inline">
        <select
          aria-label="Signal"
          value={props.signal}
          onChange={(e) => {
            props.setSignal(inputValue(e) as Signal);
          }}
        >
          {SIGNALS.map((s) => (
            <option key={s} value={s}>
              {SIGNAL_TITLES[s]}
            </option>
          ))}
        </select>
        <select
          aria-label="Capture"
          value={props.capture}
          onChange={(e) => {
            props.setCapture(inputValue(e));
          }}
        >
          <option value="">Live tail</option>
          {mine.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
        <button onClick={props.run}>Run the draft</button>
      </span>
    </div>
  );
}

function Summary({ items }: { items: PreviewItem[] }): JSX.Element {
  const s = summary(items);
  return (
    <div class="hint preview-summary">
      {items.length} items: <b>{s.changed}</b> changed · <b>{s.dropped}</b> dropped ·{" "}
      <b>{s.unchanged}</b> unchanged
      {s.errors > 0 && (
        <>
          {" "}
          · <b class="bad">{s.errors}</b> errors
        </>
      )}
    </div>
  );
}

export function Preview({ draft }: { draft: Processor[] }): JSX.Element {
  const [signal, setSignal] = useState<Signal>("traces");
  const [capture, setCapture] = useState("");
  const [res, setRes] = useState<PreviewResult | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const run = async (): Promise<void> => {
    try {
      const body = {
        signal,
        capture,
        limit: 50,
        processors: clean(draft).filter((p) => p.signal === signal),
      };
      setRes(await api<PreviewResult>("/processors/preview", { method: "POST", body }));
      setErr(null);
    } catch (e) {
      setErr(message(e));
    }
  };
  return (
    <div class="card flush">
      <Controls
        signal={signal}
        setSignal={setSignal}
        capture={capture}
        setCapture={setCapture}
        run={() => void run()}
      />
      <ErrorBanner text={err} />
      {res?.items.length === 0 && <div class="empty">No captured items for this signal.</div>}
      {res?.items.length ? <Summary items={res.items} /> : null}
      {res?.items.length ? (
        <table>
          <thead>
            <tr>
              <th class="num">#</th>
              <th>Item</th>
              <th>Result</th>
              <th>Attribute changes</th>
            </tr>
          </thead>
          <tbody>
            {res.items.map((it) => (
              <Row key={it.seq} it={it} />
            ))}
          </tbody>
        </table>
      ) : null}
    </div>
  );
}
