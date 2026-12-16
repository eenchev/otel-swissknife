// Test a draft chain on captured items before applying it.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { inputValue, usePoll } from "../lib/hooks";
import type { PreviewItem, PreviewResult, Processor } from "../lib/processors";
import { changed, clean } from "../lib/processors";
import { SIGNALS, SIGNAL_TITLES, type CaptureInfo, type Signal } from "../lib/types";

function itemName(it: PreviewItem["before"]): string {
  const n = it.item.name ?? it.item.body ?? "";
  return typeof n === "string" ? n : JSON.stringify(n);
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
      <td class="mono trunc small">
        {it.after ? JSON.stringify(it.after.item.attributes ?? {}) : "–"}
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
      {res?.items.length ? (
        <table>
          <thead>
            <tr>
              <th class="num">#</th>
              <th>Item</th>
              <th>Result</th>
              <th>Attributes after</th>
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
