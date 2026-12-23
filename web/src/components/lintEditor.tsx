// A code textarea that underlines findings: red for errors, yellow for
// deprecated syntax, with the message on hover and a list below. With a
// lang it also colors the syntax and has a Format button (Shift+Alt+F).
import type { ComponentChildren, JSX } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { formatCode } from "../lib/codeFormat";
import type { Lang } from "../lib/highlight";
import { useNarrow } from "../lib/hooks";
import { CodeLines } from "./code";
import { CopyButton } from "./ui";

export interface Mark {
  severity: "error" | "warning";
  message: string;
  line: number; // from 1
  col: number; // from 1
  end_col: number; // after the last character
}

interface Piece {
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

function LintList(props: { marks: Mark[]; onPick: (m: Mark) => void }): JSX.Element | null {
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

// tipAt finds the mark under the mouse, if any.
function tipAt(e: MouseEvent, marks: Mark[]): Tip | null {
  const box = (e.currentTarget as HTMLElement).parentElement;
  const spans = box?.querySelectorAll<HTMLElement>("span[data-mark]") ?? [];
  for (const s of spans) {
    for (const r of s.getClientRects()) {
      const inside =
        e.clientX >= r.left &&
        e.clientX <= r.right &&
        e.clientY >= r.top &&
        e.clientY <= r.bottom + 2;
      const m = marks[Number(s.dataset.mark)];
      if (inside && m && box) {
        const b = box.getBoundingClientRect();
        return { x: e.clientX - b.left, y: e.clientY - b.top, m };
      }
    }
  }
  return null;
}

// useFormat formats the text of lang. It keeps the error of a failed
// format until the text changes.
function useFormat(
  lang: Lang | undefined,
  value: string,
  onInput: (v: string) => void,
): [string, () => void] {
  const [err, setErr] = useState({ value: "", text: "" });
  const format = async (): Promise<void> => {
    if (!lang) {
      return;
    }
    const r = await formatCode(lang, value);
    if ("error" in r) {
      setErr({ value, text: r.error });
      return;
    }
    setErr({ value: "", text: "" });
    onInput(r.text);
  };
  return [
    err.value === value ? err.text : "",
    () => {
      void format();
    },
  ];
}

// FormatBar has the Format button, an optional Copy button, the error of
// the last format and, on the right, the actions of the page (such as Apply).
function FormatBar(props: {
  onFormat: () => void;
  error: string;
  copy?: string;
  actions?: ComponentChildren;
}): JSX.Element {
  return (
    <div class="inline code-tools">
      <span class="inline code-acts">
        <button class="head-act" title="Shift+Alt+F" onClick={props.onFormat}>
          Format
        </button>
        {props.copy !== undefined && <CopyButton text={props.copy} quiet />}
      </span>
      {props.error && <span class="bad-text">{props.error}</span>}
      {props.actions && <span class="inline code-actions">{props.actions}</span>}
    </div>
  );
}

// TipBox is the message of the mark under the mouse.
function TipBox({ tip }: { tip: Tip }): JSX.Element {
  return (
    <div
      class={"lint-tip " + tip.m.severity}
      style={{ left: `${String(tip.x + 12)}px`, top: `${String(tip.y + 16)}px` }}
    >
      {tip.m.message}
    </div>
  );
}

// fit sets the height of a textarea to its text, or clears it.
function fit(t: HTMLTextAreaElement, grow: boolean): void {
  t.style.height = "";
  if (grow) {
    t.style.height = `${String(t.scrollHeight + 2)}px`;
  }
}

// useFit makes the editor grow with its text on a phone, where the lines
// wrap: no inner scroll and no resize handle. It returns true there.
function useFit(ta: { current: HTMLTextAreaElement | null }, value: string): boolean {
  const narrow = useNarrow();
  useLayoutEffect(() => {
    if (ta.current) {
      fit(ta.current, narrow);
    }
  }, [ta, narrow, value]);
  return narrow;
}

export function LintEditor(props: {
  value: string;
  onInput: (v: string) => void;
  marks?: Mark[];
  lang?: Lang;
  rows?: number;
  list?: boolean;
  placeholder?: string;
  label?: string;
  copy?: boolean; // shows a Copy button next to Format
  actions?: ComponentChildren; // in the Format row, on the right
}): JSX.Element {
  const marks = props.marks ?? [];
  const { lang } = props;
  const [fmtErr, format] = useFormat(lang, props.value, props.onInput);
  const ta = useRef<HTMLTextAreaElement>(null);
  const narrow = useFit(ta, props.value);
  const [scroll, setScroll] = useState({ top: 0, left: 0 });
  const [tip, setTip] = useState<Tip | null>(null);
  const hover = (e: MouseEvent): void => {
    setTip(tipAt(e, marks));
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
      <div
        class={["lint-editor", lang && "code-editor", narrow && "wrap"].filter(Boolean).join(" ")}
      >
        {lang && <CodeLines lang={lang} text={props.value} top={scroll.top} left={scroll.left} />}
        <textarea
          ref={ta}
          class="mono"
          aria-label={props.label}
          wrap={narrow ? "soft" : "off"}
          spellcheck={false}
          placeholder={props.placeholder}
          rows={props.rows ?? Math.max(4, props.value.split("\n").length + 1)}
          value={props.value}
          onInput={(e) => {
            props.onInput(e.currentTarget.value);
          }}
          onKeyDown={(e) => {
            if (e.shiftKey && e.altKey && e.code === "KeyF") {
              e.preventDefault();
              format();
            }
          }}
          onScroll={(e) => {
            setScroll({ top: e.currentTarget.scrollTop, left: e.currentTarget.scrollLeft });
          }}
          onMouseMove={hover}
          onMouseLeave={() => {
            setTip(null);
          }}
        />
        <Overlay text={props.value} marks={marks} top={scroll.top} left={scroll.left} />
        {tip && <TipBox tip={tip} />}
      </div>
      {lang && (
        <FormatBar
          onFormat={format}
          error={fmtErr}
          copy={props.copy ? props.value : undefined}
          actions={props.actions}
        />
      )}
      {props.list !== false && <LintList marks={marks} onPick={pick} />}
    </div>
  );
}
