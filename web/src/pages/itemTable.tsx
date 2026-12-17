// The table of captured items. A long list renders only the rows near the
// view (lib/virtual.ts), so a capture of thousands of items stays fast.
import type { JSX } from "preact";
import { useRef } from "preact/hooks";

import { Pill } from "../components/ui";
import { fmtTime } from "../lib/format";
import { rowKey } from "../lib/keys";
import type { CapturedItem, Signal } from "../lib/types";
import { VIRTUAL_MIN, useVirtual } from "../lib/virtual";
import { type Column, backend, columnsOf } from "./itemColumns";

// Spacer keeps the height of the rows that are not rendered.
function Spacer({ h, span }: { h: number; span: number }): JSX.Element {
  return (
    <tr class="spacer" aria-hidden="true" style={{ height: `${String(h)}px` }}>
      <td colSpan={span} />
    </tr>
  );
}

function ItemRow(props: {
  r: CapturedItem;
  cols: readonly Column[];
  selected: boolean;
  picked: boolean;
  onOpen: (r: CapturedItem) => void;
  onPick: (seqs: number[], on: boolean) => void;
}): JSX.Element {
  const { r } = props;
  const [state, text] = backend(r);
  return (
    <tr
      class={props.selected ? "clickable selected" : "clickable"}
      tabIndex={0}
      aria-selected={props.selected}
      onClick={() => {
        props.onOpen(r);
      }}
      onKeyDown={(e) => {
        rowKey(e, () => {
          props.onOpen(r);
        });
      }}
    >
      <td
        class="pick"
        onClick={(e) => {
          e.stopPropagation();
        }}
      >
        <input
          type="checkbox"
          aria-label="Select"
          checked={props.picked}
          onChange={(e) => {
            props.onPick([r.seq], (e.target as HTMLInputElement).checked);
          }}
        />
      </td>
      <td class="mono">{fmtTime(r.captured)}</td>
      <td class="small trunc">{r.service ?? "–"}</td>
      {props.cols.map(([l, f]) => {
        const v = f(r);
        return (
          <td
            key={l}
            class={l === "Attributes" ? "small trunc attrs" : "small trunc"}
            title={v}
            style={r.error ? { color: "var(--bad)" } : undefined}
          >
            {v}
          </td>
        );
      })}
      <td>
        <Pill state={state}>{text}</Pill>
      </td>
    </tr>
  );
}

export function ItemTable(props: {
  items: CapturedItem[];
  signal: Signal;
  sel: number | undefined;
  onOpen: (r: CapturedItem) => void;
  picked: Set<number>;
  onPick: (seqs: number[], on: boolean) => void;
  // onHover lets the list stay still while the pointer is on it, so that
  // a click opens the row that the user sees.
  onHover: (inside: boolean) => void;
}): JSX.Element {
  const cols = columnsOf(props.signal);
  const ref = useRef<HTMLDivElement>(null);
  const w = useVirtual(props.items.length, ref);
  const span = cols.length + 4;
  return (
    <div
      ref={ref}
      class={props.items.length >= VIRTUAL_MIN ? "table-wrap virtual" : "table-wrap"}
      onMouseEnter={() => {
        props.onHover(true);
      }}
      onMouseLeave={() => {
        props.onHover(false);
      }}
    >
      <table>
        <thead>
          <tr>
            <th class="pick">
              <input
                type="checkbox"
                aria-label="Select all shown"
                checked={
                  props.items.length > 0 && props.items.every((r) => props.picked.has(r.seq))
                }
                onChange={(e) => {
                  props.onPick(
                    props.items.map((r) => r.seq),
                    (e.target as HTMLInputElement).checked,
                  );
                }}
              />
            </th>
            <th>Received</th>
            <th>Service</th>
            {cols.map(([l]) => (
              <th key={l}>{l}</th>
            ))}
            <th>Backend</th>
          </tr>
        </thead>
        <tbody>
          {w.padTop > 0 && <Spacer h={w.padTop} span={span} />}
          {props.items.slice(w.start, w.end).map((r) => (
            <ItemRow
              key={r.seq}
              r={r}
              cols={cols}
              selected={props.sel === r.seq}
              picked={props.picked.has(r.seq)}
              onOpen={props.onOpen}
              onPick={props.onPick}
            />
          ))}
          {w.padBottom > 0 && <Spacer h={w.padBottom} span={span} />}
        </tbody>
      </table>
    </div>
  );
}
