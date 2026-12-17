// lazyPage loads the code of a page when it is first shown, so the first
// load of the UI is smaller.
import type { ComponentType, JSX } from "preact";
import { useEffect, useState } from "preact/hooks";
import { Loading } from "../components/ui";

export function lazyPage<P extends object>(
  load: () => Promise<ComponentType<P>>,
): (props: P) => JSX.Element {
  let cached: ComponentType<P> | null = null;
  return function Lazy(props: P): JSX.Element {
    const [C, setC] = useState<ComponentType<P> | null>(() => cached);
    const [err, setErr] = useState<string | null>(null);
    useEffect(() => {
      if (C) {
        return;
      }
      load().then(
        (c) => {
          cached = c;
          setC(() => c);
        },
        (e: unknown) => {
          setErr(String(e));
        },
      );
    }, [C]);
    if (err) {
      return <div class="banner error">Could not load the page: {err}. Reload the page.</div>;
    }
    return C ? <C {...props} /> : <Loading />;
  };
}
