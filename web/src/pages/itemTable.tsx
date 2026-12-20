// The table of captured items. A long list renders only the rows near the
// view (lib/virtual.ts), so a capture of thousands of items stays fast.
import type { JSX } from "preact";
import { useRef } from "preact/hooks";

import { Pill } from "../components/ui";
import { fmtTime } from "../lib/format";
import { rowKey } from "../lib/keys";
import type { ItemRow, Signal } from "../lib/types";
import { VIRTUAL_MIN, useVirtual } from "../lib/virtual";
import { useHiddenColumns } from "./columnPicker";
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
  r: ItemRow;
  cols: readonly Column[];
  service: boolean;
  backend: boolean;
  selected: boolean;
  picked: boolean;
  onOpen: (r: ItemRow) => void;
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
          class="switch"
          aria-label="Select"
          checked={props.picked}
          onChange={(e) => {
            props.onPick([r.seq], (e.target as HTMLInputElement).checked);
          }}
        />
      </td>
      <td class="mono">{fmtTime(r.captured)}</td>
      {props.service && <td class="small trunc">{r.service ?? "–"}</td>}
      {props.cols.map(([l, f]) => {
        const v = f(r);
        return (
          <td
            key={l}
            class={`small trunc${l === "Attributes" ? " attrs" : ""}${r.error ? " text-bad" : ""}`}
            title={v}
          >
            {v}
          </td>
        );
      })}
      {props.backend && (
        <td>
          <Pill state={state}>{text}</Pill>
        </td>
      )}
    </tr>
  );
}

export function ItemTable(props: {
  items: ItemRow[];
  signal: Signal;
  sel: number | undefined;
  onOpen: (r: ItemRow) => void;
  picked: Set<number>;
  onPick: (seqs: number[], on: boolean) => void;
  // onHover lets the list stay still while the pointer is on it, so that
  // a click opens the row that the user sees.
  onHover: (inside: boolean) => void;
}): JSX.Element {
  const hidden = useHiddenColumns(props.signal);
  const cols = columnsOf(props.signal).filter(([l]) => !hidden.has(l));
  const service = !hidden.has("Service");
  const showBackend = !hidden.has("Backend");
  const ref = useRef<HTMLDivElement>(null);
  const w = useVirtual(props.items.length, ref);
  const span = cols.length + 2 + Number(service) + Number(showBackend);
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
                class="switch"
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
            {service && <th>Service</th>}
            {cols.map(([l]) => (
              <th key={l}>{l}</th>
            ))}
            {showBackend && <th>Backend</th>}
          </tr>
        </thead>
        <tbody>
          {w.padTop > 0 && <Spacer h={w.padTop} span={span} />}
          {props.items.slice(w.start, w.end).map((r) => (
            <ItemRow
              key={r.seq}
              r={r}
              cols={cols}
              service={service}
              backend={showBackend}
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
