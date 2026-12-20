// The columns of the item list that the user hides, per signal. The
// browser keeps them (localStorage). The ⋯ menu of the list opens the
// picker: a row of switches, one for each column.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Check, CloseButton } from "../components/ui";
import type { Signal } from "../lib/types";
import { columnsOf } from "./itemColumns";

const KEY = "osk.hiddenColumns.";
const EVENT = "osk-columns";

/** The columns that a user can hide. Received always shows. */
export function hideable(s: Signal): string[] {
  return ["Service", ...columnsOf(s).map(([l]) => l), "Backend"];
}

export function hiddenColumns(s: Signal): Set<string> {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(KEY + s) ?? "[]");
    return new Set(Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []);
  } catch {
    return new Set();
  }
}

export function setHidden(s: Signal, hidden: Set<string>): void {
  localStorage.setItem(KEY + s, JSON.stringify([...hidden]));
  window.dispatchEvent(new Event(EVENT));
}

/** useHiddenColumns is the hidden columns of a signal; it changes when the picker changes them. */
export function useHiddenColumns(s: Signal): Set<string> {
  const [hidden, set] = useState(() => hiddenColumns(s));
  useEffect(() => {
    const load = (): void => {
      set(hiddenColumns(s));
    };
    load();
    window.addEventListener(EVENT, load);
    return () => {
      window.removeEventListener(EVENT, load);
    };
  }, [s]);
  return hidden;
}

/** ColumnPicker shows a switch for each column of the item list. */
export function ColumnPicker(props: { signal: Signal; onClose: () => void }): JSX.Element {
  const hidden = useHiddenColumns(props.signal);
  return (
    <div class="col-picker" role="group" aria-label="Columns of the list">
      <span class="hint">Columns</span>
      {hideable(props.signal).map((c) => (
        <Check
          key={c}
          checked={!hidden.has(c)}
          onChange={(on) => {
            const next = new Set(hidden);
            if (on) {
              next.delete(c);
            } else {
              next.add(c);
            }
            setHidden(props.signal, next);
          }}
        >
          {c}
        </Check>
      ))}
      <CloseButton onClick={props.onClose} />
    </div>
  );
}
