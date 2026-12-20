// useMorph makes a fold or unfold smooth: when the key changes, the box
// grows or shrinks from its old height to its new one, and the new content
// fades in. Without motion (prefers-reduced-motion) the change is at once.
import { useLayoutEffect, useRef } from "preact/hooks";

export const MORPH_MS = 180;

function reducedMotion(): boolean {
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
  if (was === undefined || was === key || !from || from === to || reducedMotion()) {
    return false;
  }
  if (!("animate" in el)) {
    return false;
  }
  const opts = { duration: MORPH_MS, easing: "ease-out" };
  el.animate(
    [
      { height: `${String(from)}px`, overflow: "hidden" },
      { height: `${String(to)}px`, overflow: "hidden" },
    ],
    opts,
  );
  el.animate([{ opacity: 0.4 }, { opacity: 1 }], opts);
  return true;
}

export function useMorph(key: string): { current: HTMLDivElement | null } {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    morph(ref.current, key);
  });
  return ref;
}
