import { useCallback, useEffect, useRef, useState } from "preact/hooks";

import { message } from "./api";

export type Poll<T> = [data: T | null, error: string | null, reload: () => void];

// usePoll calls fn now and every `ms` while `active`; deps restart it.
export function usePoll<T>(
  fn: () => Promise<T>,
  deps: readonly unknown[],
  ms = 2000,
  active = true,
): Poll<T> {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const fnRef = useRef(fn);
  // Keep the latest fn without restarting the poll; updated after render.
  useEffect(() => {
    fnRef.current = fn;
  });
  const load = useCallback(() => {
    fnRef.current().then(
      (v) => {
        setData(v);
        setError(null);
      },
      (e: unknown) => {
        setError(message(e));
      },
    );
  }, []);
  useEffect(() => {
    load();
    if (!active) {
      return undefined;
    }
    const id = setInterval(load, ms);
    return () => {
      clearInterval(id);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- deps are the caller's
  }, [...deps, active, ms, load]);
  return [data, error, load];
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
