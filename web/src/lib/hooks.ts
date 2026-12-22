import { useCallback, useEffect, useRef, useState } from "preact/hooks";

import { message } from "./api";

type Poll<T> = [data: T | null, error: string | null, reload: () => void];

/** SLOW_FACTOR spaces the polls of a slow call: the next waits 3× its time. */
const SLOW_FACTOR = 3;
const MAX_WAIT = 30_000;

/**
 * MAIN_POLL is the shortest poll of Main (the main role): its data comes
 * from the shared storage, which the other processes write every few
 * seconds, so a faster poll shows nothing new. A standalone process uses
 * the poll of each view.
 */
export const MAIN_POLL = 5000;

let pollFloor = 0;

/** setPollFloor sets the shortest poll of all views, from the role. */
export function setPollFloor(ms: number): void {
  pollFloor = ms;
}

/** pollWait is the wait before the next poll: `ms`, or longer after a slow call. */
export function pollWait(ms: number, took: number): number {
  const wait = Math.max(ms, pollFloor);
  return Math.min(Math.max(wait, took * SLOW_FACTOR), Math.max(wait, MAX_WAIT));
}

const RELOAD = "osk-reload";

/** reloadPolls makes each poll on the screen call now, also a paused one. */
export function reloadPolls(): void {
  dispatchEvent(new Event(RELOAD));
}

/** onShowOrReload calls shown when the tab shows or hides, and reload on reloadPolls. */
function onShowOrReload(shown: () => void, reload: () => void): () => void {
  document.addEventListener("visibilitychange", shown);
  addEventListener(RELOAD, reload);
  return () => {
    document.removeEventListener("visibilitychange", shown);
    removeEventListener(RELOAD, reload);
  };
}

/**
 * usePoll calls fn now and then again `ms` after each answer, while
 * `active`; deps restart it. Calls never overlap, and a slow call makes
 * the next one wait longer (pollWait). reloadPolls makes it call at once. While the tab is hidden, it waits,
 * and it calls fn as soon as the tab shows again.
 */
export function usePoll<T>(
  fn: () => Promise<T>,
  deps: readonly unknown[],
  ms = 2000,
  active = true,
): Poll<T> {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const fnRef = useRef(fn);
  // genRef counts the deps changes. An answer to an older one comes too late:
  // it is dropped, so the data does not jump back to an older search.
  const genRef = useRef(0);
  // Calls can overlap (reload during a poll): an answer to an older call than
  // the one on the screen is dropped too.
  const lastRef = useRef(0);
  const shownRef = useRef(0);
  // Keep the latest fn without restarting the poll; updated after render.
  useEffect(() => {
    fnRef.current = fn;
  });
  const load = useCallback((): Promise<void> => {
    const g = genRef.current;
    const n = ++lastRef.current;
    const newest = (): boolean => {
      if (g !== genRef.current || n < shownRef.current) {
        return false;
      }
      shownRef.current = n;
      return true;
    };
    return fnRef.current().then(
      (v) => {
        if (newest()) {
          setData(v);
          setError(null);
        }
      },
      (e: unknown) => {
        if (newest()) {
          setError(message(e));
        }
      },
    );
  }, []);
  useEffect(() => {
    genRef.current++;
    let alive = true; // false once deps change or the component goes
    let timer: ReturnType<typeof setTimeout> | undefined;
    let [waiting, newest] = [false, 0]; // a call waits for the tab to show; the newest call sets the timer
    const call = (): void => {
      clearTimeout(timer);
      const start = Date.now();
      const n = ++newest;
      void load().then(() => {
        if (active && alive && n === newest) {
          timer = setTimeout(next, pollWait(ms, Date.now() - start));
        }
      });
    };
    const next = (): void => {
      if (document.hidden) {
        waiting = true;
      } else {
        call();
      }
    };
    const shown = (): void => {
      if (waiting && !document.hidden) {
        waiting = false;
        call();
      }
    };
    call();
    const stop = onShowOrReload(shown, call);
    return () => {
      alive = false;
      clearTimeout(timer);
      stop();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- deps are the caller's
  }, [...deps, active, ms, load]);
  const reload = useCallback(() => {
    void load();
  }, [load]);
  return [data, error, reload];
}

/** hashQuery is the query of the hash route, for example tab=captures&item=4. */
export function hashQuery(): URLSearchParams {
  return new URLSearchParams(location.hash.split("?")[1] ?? "");
}

/**
 * replaceQuery puts values in the query of the hash route, so that the URL
 * is a link to the view as it is now. An empty value removes the key. It
 * changes the history entry and fires no hashchange: the page does not load
 * again.
 */
export function replaceQuery(values: Record<string, string | null | undefined>): void {
  const [path = "", qs = ""] = location.hash.slice(1).split("?");
  const q = new URLSearchParams(qs);
  for (const [k, v] of Object.entries(values)) {
    if (v) {
      q.set(k, v);
    } else {
      q.delete(k);
    }
  }
  const s = q.toString();
  history.replaceState(history.state, "", "#" + path + (s ? "?" + s : ""));
}

function currentHash(): string {
  return location.hash.slice(1) || "/";
}

export function useHash(): string {
  const [hash, setHash] = useState(currentHash);
  useEffect(() => {
    const on = (): void => {
      setHash(currentHash());
    };
    addEventListener("hashchange", on);
    return () => {
      removeEventListener("hashchange", on);
    };
  }, []);
  return hash;
}

// useDebounced returns value once it has not changed for ms.
export function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => {
      setV(value);
    }, ms);
    return () => {
      clearTimeout(t);
    };
  }, [value, ms]);
  return v;
}

// inputValue reads the value of the input an event came from.
export function inputValue(e: Event): string {
  return (e.currentTarget as HTMLInputElement).value;
}

export function inputChecked(e: Event): boolean {
  return (e.currentTarget as HTMLInputElement).checked;
}

const NARROW = "(max-width: 760px)";

function narrowQuery(): MediaQueryList | null {
  return typeof matchMedia === "function" ? matchMedia(NARROW) : null;
}

// useNarrow is true on phone widths (the CSS breakpoint of 760px). It
// follows changes of the window size.
export function useNarrow(): boolean {
  const [narrow, setNarrow] = useState(() => narrowQuery()?.matches ?? false);
  useEffect(() => {
    const mq = narrowQuery();
    if (!mq) {
      return;
    }
    const on = (): void => {
      setNarrow(mq.matches);
    };
    mq.addEventListener("change", on);
    return () => {
      mq.removeEventListener("change", on);
    };
  }, []);
  return narrow;
}

/**
 * useAttempt runs a change, such as Clear or Reset, and keeps its error for
 * an ErrorBanner. A failed change never becomes an unhandled error.
 */
export function useAttempt(): [string | null, (fn: () => Promise<unknown>) => void] {
  const [err, setErr] = useState<string | null>(null);
  const attempt = (fn: () => Promise<unknown>): void => {
    setErr(null);
    fn().catch((e: unknown) => {
      setErr(message(e));
    });
  };
  return [err, attempt];
}
