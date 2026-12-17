// Focus helpers for the keyboard: a dialog keeps the focus inside it, a
// menu moves with the arrow keys, and the focus goes back to where it was
// when a dialog closes.
import { useEffect } from "preact/hooks";

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** focusables are the elements in root that the Tab key goes to, in order. */
export function focusables(root: HTMLElement): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(FOCUSABLE)];
}

/** trapTab keeps the Tab key inside root: after the last element it goes to the first one. */
export function trapTab(e: KeyboardEvent, root: HTMLElement): void {
  if (e.key !== "Tab") {
    return;
  }
  const all = focusables(root);
  const first = all[0];
  const last = all[all.length - 1];
  if (!first || !last) {
    e.preventDefault();
    return;
  }
  const at = document.activeElement;
  if (e.shiftKey && (at === first || !root.contains(at))) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && (at === last || !root.contains(at))) {
    e.preventDefault();
    first.focus();
  }
}

/** menuKey moves the focus in a menu: ↑ and ↓ go to the item above or below, Home and End to the ends. */
export function menuKey(e: KeyboardEvent, root: HTMLElement): void {
  const items = [...root.querySelectorAll<HTMLElement>('[role="menuitem"]')];
  if (items.length === 0) {
    return;
  }
  const at = items.indexOf(document.activeElement as HTMLElement);
  const last = items.length - 1;
  const next: Record<string, number> = {
    ArrowDown: at >= last ? 0 : at + 1,
    ArrowUp: at <= 0 ? last : at - 1,
    Home: 0,
    End: last,
  };
  const i = next[e.key];
  if (i !== undefined) {
    e.preventDefault();
    items[i]?.focus();
  }
}

/** useRestoreFocus puts the focus back on the element that had it before open became true. */
export function useRestoreFocus(open: boolean): void {
  useEffect(() => {
    if (!open) {
      return;
    }
    const before = document.activeElement;
    return () => {
      if (before instanceof HTMLElement && before.isConnected) {
        before.focus();
      }
    };
  }, [open]);
}

/** overlayOpen tells if a popover, a menu or the palette is open: then Esc is for that one. */
export function overlayOpen(): boolean {
  return document.querySelector(".popover, .palette") !== null;
}
