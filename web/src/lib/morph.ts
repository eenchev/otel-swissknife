// useMorph makes a fold or unfold smooth: when the key changes, the box
// grows or shrinks from its old height to its new one, and only the parts
// that are new fade in. slideX slides the page beside the sidebar.
// Without motion (prefers-reduced-motion) the change is at once.
import { useLayoutEffect, useRef } from "preact/hooks";

export const MORPH_MS = 200;
// The same curve as --slide in style.css.
const EASE = "cubic-bezier(0.2, 0, 0, 1)";

// The children of each box at its last render.
const seen = new WeakMap<HTMLElement, Set<Element>>();

export function reducedMotion(): boolean {
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/**
 * morph runs after each render of the box. It keeps the height and the key
 * on the box; on a new key it animates from the height of the last render.
 * It returns true when it starts an animation.
 */
export function morph(el: HTMLElement | null, key: string): boolean {
  if (!el) {
    return false;
  }
  const from = Number(el.dataset.morphH ?? 0);
  const was = el.dataset.morphKey;
  const to = el.scrollHeight;
  el.dataset.morphH = String(to);
  el.dataset.morphKey = key;
  const before = seen.get(el);
  const now = new Set(Array.from(el.children));
  seen.set(el, now);
  if (was === undefined || was === key || !from || from === to || reducedMotion()) {
    return false;
  }
  if (!("animate" in el)) {
    return false;
  }
  const opts = { duration: MORPH_MS, easing: EASE };
  el.animate(
    [
      { height: `${String(from)}px`, overflow: "hidden" },
      { height: `${String(to)}px`, overflow: "hidden" },
    ],
    opts,
  );
  for (const c of now) {
    if (before && !before.has(c) && "animate" in c) {
      c.animate([{ opacity: 0 }, { opacity: 1 }], opts);
    }
  }
  return true;
}

export function useMorph(key: string): { current: HTMLDivElement | null } {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    morph(ref.current, key);
  });
  return ref;
}

/**
 * slideX slides a box from dx px to its place, as the sidebar slides in or
 * out beside it. It returns true when it starts an animation.
 */
export function slideX(el: HTMLElement | null, dx: number): boolean {
  if (!el || !dx || reducedMotion() || !("animate" in el)) {
    return false;
  }
  el.animate([{ transform: `translateX(${String(dx)}px)` }, { transform: "none" }], {
    duration: MORPH_MS,
    easing: EASE,
  });
  return true;
}
