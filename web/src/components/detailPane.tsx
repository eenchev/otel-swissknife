// DetailPane is the detail card next to a list. It shows only while something is
// open: without it the list has the full width. On a narrow screen it covers the
// screen, with a button back to the list. Esc
// closes it, unless the focus is in a text field or a popup is open; a view
// inside the pane that handles Esc itself calls preventDefault.
import type { ComponentChildren, JSX } from "preact";
import { useEffect } from "preact/hooks";

import { overlayOpen } from "../lib/focus";
import { CloseButton } from "./ui";

function typing(t: EventTarget | null): boolean {
  return (
    t instanceof HTMLElement &&
    (t.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(t.tagName))
  );
}

function useEscClose(open: boolean, close: () => void): void {
  useEffect(() => {
    if (!open) {
      return;
    }
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === "Escape" && !e.defaultPrevented && !overlayOpen() && !typing(e.target)) {
        close();
      }
    };
    addEventListener("keydown", onKey);
    return () => {
      removeEventListener("keydown", onKey);
    };
  }, [open, close]);
}

export function DetailPane(props: {
  open: boolean;
  onClose: () => void;
  label: string;
  children: ComponentChildren;
}): JSX.Element | null {
  useEscClose(props.open, props.onClose);
  if (!props.open) {
    return null;
  }
  return (
    <div class="card detail open" tabIndex={0} role="region" aria-label={props.label}>
      <button class="ghost detail-back" onClick={props.onClose}>
        ← Back to the list
      </button>
      <span class="detail-close">
        <CloseButton onClick={props.onClose} />
      </span>
      {props.children}
    </div>
  );
}
