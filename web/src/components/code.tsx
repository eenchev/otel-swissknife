// Syntax-highlighted code: lines of tokens with a class for each kind.
// CodeLines is the layer under an editor's textarea; Code is a read-only
// block.
import type { JSX } from "preact";
import { type Lang, tokenize } from "../lib/highlight";

export function HighlightLine(props: { lang: Lang; line: string }): JSX.Element {
  return (
    <>
      {tokenize(props.lang, props.line).map((t, i) =>
        t.kind ? (
          <span key={i} class={"tk-" + t.kind}>
            {t.text}
          </span>
        ) : (
          t.text
        ),
      )}
    </>
  );
}

export function CodeLines(props: {
  lang: Lang;
  text: string;
  top: number;
  left: number;
}): JSX.Element {
  return (
    <pre class="lint-overlay code-layer" aria-hidden="true">
      <div style={{ transform: `translate(${String(-props.left)}px, ${String(-props.top)}px)` }}>
        {props.text.split("\n").map((l, i) => (
          <div key={i}>
            <HighlightLine lang={props.lang} line={l} />
            {"\n"}
          </div>
        ))}
      </div>
    </pre>
  );
}

export function Code(props: {
  lang: Lang;
  text: string;
  class?: string;
  label?: string;
}): JSX.Element {
  const lines = props.text.split("\n");
  return (
    <pre class={props.class ?? "json"} aria-label={props.label}>
      {lines.map((l, i) => (
        <span key={i}>
          <HighlightLine lang={props.lang} line={l} />
          {i < lines.length - 1 && "\n"}
        </span>
      ))}
    </pre>
  );
}
