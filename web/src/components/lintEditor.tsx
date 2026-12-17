// A code textarea that underlines findings: red for errors, yellow for
// deprecated syntax, with the message on hover and a list below.
import type { JSX } from "preact";
import { useRef, useState } from "preact/hooks";

export interface Mark {
  severity: "error" | "warning";
  message: string;
  line: number; // from 1
  col: number; // from 1
  end_col: number; // after the last character
}

export interface Piece {
  text: string;
  mark?: number; // index in marks
}

// markLine splits one line into pieces; marks that overlap an earlier one
// are left out of the underline (they stay in the list).
export function markLine(text: string, line: number, marks: Mark[]): Piece[] {
  const own = marks
    .map((m, i) => ({ m, i }))
    .filter(({ m }) => m.line === line)
    .sort((a, b) => a.m.col - b.m.col);
  const out: Piece[] = [];
  let at = 0;
  for (const { m, i } of own) {
    const from = Math.max(m.col - 1, at);
    const to = Math.min(Math.max(m.end_col - 1, from + 1), Math.max(text.length, from + 1));
    if (from >= to || m.col - 1 < at) {
      continue;
    }
    if (from > at) {
      out.push({ text: text.slice(at, from) });
    }
    out.push({ text: text.slice(from, to) || " ", mark: i });
    at = to;
  }
  if (at < text.length || out.length === 0) {
    out.push({ text: text.slice(at) });
  }
  return out;
}

// offsetOf is the character offset of a line and column in text.
export function offsetOf(text: string, line: number, col: number): number {
  const lines = text.split("\n");
  let off = 0;
  for (let i = 0; i < line - 1 && i < lines.length; i++) {
    off += (lines[i] ?? "").length + 1;
  }
  return off + col - 1;
}

interface Tip {
  x: number;
  y: number;
  m: Mark;
}

function Overlay(props: { text: string; marks: Mark[]; top: number; left: number }): JSX.Element {
  return (
    <pre class="lint-overlay" aria-hidden="true">
      <div style={{ transform: `translate(${String(-props.left)}px, ${String(-props.top)}px)` }}>
        {props.text.split("\n").map((l, li) => (
          <div key={li}>
            {markLine(l, li + 1, props.marks).map((p, pi) =>
              p.mark === undefined ? (
                p.text
              ) : (
                <span
                  key={pi}
                  data-mark={p.mark}
                  class={"lint-" + (props.marks[p.mark]?.severity ?? "error")}
                >
                  {p.text}
                </span>
              ),
            )}
            {"\n"}
          </div>
        ))}
      </div>
    </pre>
  );
}

export function LintList(props: { marks: Mark[]; onPick: (m: Mark) => void }): JSX.Element | null {
  if (props.marks.length === 0) {
    return null;
  }
  return (
    <ul class="lint-list">
      {props.marks.map((m, i) => (
        <li
          key={i}
          class={"lint-item " + m.severity}
          onClick={() => {
            props.onPick(m);
          }}
        >
          <span class="lint-pos">line {m.line}</span> {m.message}
        </li>
      ))}
    </ul>
  );
}

export function LintEditor(props: {
  value: string;
  onInput: (v: string) => void;
  marks: Mark[];
  rows?: number;
  list?: boolean;
  placeholder?: string;
}): JSX.Element {
  const ta = useRef<HTMLTextAreaElement>(null);
  const [scroll, setScroll] = useState({ top: 0, left: 0 });
  const [tip, setTip] = useState<Tip | null>(null);
  const hover = (e: MouseEvent): void => {
    const box = (e.currentTarget as HTMLElement).parentElement;
    const spans = box?.querySelectorAll<HTMLElement>("span[data-mark]") ?? [];
    for (const s of spans) {
      for (const r of s.getClientRects()) {
        if (
          e.clientX >= r.left &&
          e.clientX <= r.right &&
          e.clientY >= r.top &&
          e.clientY <= r.bottom + 2
        ) {
          const m = props.marks[Number(s.dataset.mark)];
          if (m && box) {
            const b = box.getBoundingClientRect();
            setTip({ x: e.clientX - b.left, y: e.clientY - b.top, m });
            return;
          }
        }
      }
    }
    setTip(null);
  };
  const pick = (m: Mark): void => {
    const t = ta.current;
    if (t) {
      const from = offsetOf(props.value, m.line, m.col);
      t.focus();
      t.setSelectionRange(from, offsetOf(props.value, m.line, m.end_col));
    }
  };
  return (
    <div class="stack">
      <div class="lint-editor">
        <textarea
          ref={ta}
          class="mono"
          wrap="off"
          spellcheck={false}
          placeholder={props.placeholder}
          rows={props.rows ?? Math.max(4, props.value.split("\n").length + 1)}
          value={props.value}
          onInput={(e) => {
            props.onInput(e.currentTarget.value);
          }}
          onScroll={(e) => {
            setScroll({ top: e.currentTarget.scrollTop, left: e.currentTarget.scrollLeft });
          }}
          onMouseMove={hover}
          onMouseLeave={() => {
            setTip(null);
          }}
        />
        <Overlay text={props.value} marks={props.marks} top={scroll.top} left={scroll.left} />
        {tip && (
          <div
            class={"lint-tip " + tip.m.severity}
            style={{ left: `${String(tip.x + 12)}px`, top: `${String(tip.y + 16)}px` }}
          >
            {tip.m.message}
          </div>
        )}
      </div>
      {props.list !== false && <LintList marks={props.marks} onPick={pick} />}
    </div>
  );
}
