// Swap changes the subject of a part of a page, such as the instance of its
// cards, without a flicker: the last content stays until the new one has
// its data.
import type { JSX } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";

/** SWAP_MAX is how long the last content stays: then a slow answer shows Loading. */
const SWAP_MAX = 1000;

/**
 * Swap renders the content of id. When id changes, the content of the new id
 * loads out of view, and comes in when it has no .loading element. Until
 * then the last content shows, but it is inert: no one can change a setting
 * of the wrong instance. The two never share state, so open forms close.
 */
export function Swap(props: { id: string; children: (id: string) => JSX.Element }): JSX.Element {
  const { id } = props;
  const [shown, setShown] = useState(id);
  const next = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = next.current;
    if (id === shown || !el) {
      return;
    }
    const show = (): void => {
      setShown(id);
    };
    const check = (): void => {
      if (!el.querySelector(".loading")) {
        show();
      }
    };
    const seen = new MutationObserver(check);
    seen.observe(el, { childList: true, subtree: true });
    const timer = setTimeout(show, SWAP_MAX);
    check();
    return () => {
      seen.disconnect();
      clearTimeout(timer);
    };
  }, [id, shown]);
  return (
    <>
      {(id === shown ? [id] : [shown, id]).map((k) => (
        <div
          key={k}
          class="stack"
          ref={k === id ? next : undefined}
          hidden={k !== shown}
          inert={k !== id}
        >
          {props.children(k)}
        </div>
      ))}
    </>
  );
}
