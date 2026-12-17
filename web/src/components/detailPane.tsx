// DetailPane is the detail card next to a list. On a narrow screen it covers
// the screen while something is open, with a button back to the list.
import type { ComponentChildren, JSX } from "preact";

export function DetailPane(props: {
  open: boolean;
  onClose: () => void;
  label: string;
  children: ComponentChildren;
}): JSX.Element {
  return (
    <div
      class={props.open ? "card detail open" : "card detail"}
      tabIndex={0}
      role="region"
      aria-label={props.label}
    >
      {props.open && (
        <button class="ghost detail-back" onClick={props.onClose}>
          ← Back to the list
        </button>
      )}
      {props.children}
    </div>
  );
}
