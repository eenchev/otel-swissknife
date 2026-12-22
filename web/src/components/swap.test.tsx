import { act, render, screen } from "@testing-library/preact";
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Swap } from "./swap";

// done finishes the load of a content, by id.
const done = new Map<string, () => void>();

function Card({ id }: { id: string }): JSX.Element {
  const [ready, setReady] = useState(false);
  useEffect(() => {
    done.set(id, () => {
      setReady(true);
    });
  }, [id]);
  return ready ? <button>{"card " + id}</button> : <div class="loading">{"load " + id}</div>;
}

const view = (id: string): JSX.Element => <Swap id={id}>{(k) => <Card id={k} />}</Swap>;
const box = (text: string): HTMLElement | null | undefined =>
  screen.queryByText(text)?.closest<HTMLElement>(".stack");
const finish = (id: string): Promise<void> =>
  act(async () => {
    done.get(id)?.();
    await Promise.resolve();
  });

describe("Swap", () => {
  it("keeps the last content, inert, until the new one is ready", async () => {
    const { rerender } = render(view("a"));
    await finish("a");
    expect(box("card a")?.hasAttribute("inert")).toBe(false);
    rerender(view("b"));
    expect(box("card a")?.hidden).toBe(false);
    expect(box("card a")?.hasAttribute("inert")).toBe(true);
    expect(box("load b")?.hidden).toBe(true);
    await finish("b");
    await vi.waitFor(() => {
      expect(box("card b")?.hidden).toBe(false);
    });
    expect(box("card b")?.hasAttribute("inert")).toBe(false);
    expect(box("card a")).toBeUndefined();
  });

  it("shows the load of a slow answer", async () => {
    vi.useFakeTimers();
    const { rerender } = render(view("a"));
    rerender(view("b"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1100);
    });
    vi.useRealTimers();
    expect(box("load b")?.hidden).toBe(false);
    expect(box("load a")).toBeUndefined();
  });
});
