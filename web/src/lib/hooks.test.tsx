import { render, screen } from "@testing-library/preact";
import type { JSX } from "preact";
import { describe, expect, it, vi } from "vitest";

import { MAIN_POLL, pollWait, setPollFloor, usePoll } from "./hooks";

function Show(props: { q: string; load: (q: string) => Promise<string> }): JSX.Element {
  const [data] = usePoll(() => props.load(props.q), [props.q], 60_000, false);
  return <p>{data ?? "none"}</p>;
}

describe("usePoll", () => {
  it("drops a late answer to an older search", async () => {
    const wait: Record<string, (v: string) => void> = {};
    const load = (q: string): Promise<string> =>
      new Promise((resolve) => {
        wait[q] = resolve;
      });
    const { rerender } = render(<Show q="old" load={load} />);
    rerender(<Show q="new" load={load} />);
    wait.new?.("new answer");
    await screen.findByText("new answer");
    wait.old?.("old answer");
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getByText("new answer")).toBeTruthy();
  });

  it("drops a late answer to an older call", async () => {
    const wait: ((v: string) => void)[] = [];
    const Reload = (): JSX.Element => {
      const [data, , reload] = usePoll(
        () => new Promise<string>((r) => wait.push(r)),
        [],
        60_000,
        false,
      );
      return <button onClick={reload}>{data ?? "none"}</button>;
    };
    render(<Reload />);
    screen.getByRole("button").click();
    wait[1]?.("after the change");
    await screen.findByText("after the change");
    wait[0]?.("before the change");
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getByText("after the change")).toBeTruthy();
  });
});

function Count(props: { load: () => Promise<number> }): JSX.Element {
  const [data] = usePoll(props.load, [], 10, true);
  return <p>{data === null ? "none" : `n=${String(data)}`}</p>;
}

describe("usePoll timing", () => {
  it("never overlaps calls and waits while the tab is hidden", async () => {
    let calls = 0;
    let open = 0;
    let most = 0;
    const load = (): Promise<number> => {
      calls++;
      open++;
      most = Math.max(most, open);
      return new Promise((resolve) =>
        setTimeout(() => {
          open--;
          resolve(calls);
        }, 30),
      );
    };
    const { unmount } = render(<Count load={load} />);
    await screen.findByText("n=1");
    await vi.waitFor(() => {
      expect(calls).toBeGreaterThan(1);
    }, 5000);
    expect(most).toBe(1);
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    await new Promise((r) => setTimeout(r, 80));
    const whileHidden = calls;
    await new Promise((r) => setTimeout(r, 120));
    expect(calls).toBe(whileHidden);
    hidden.mockReturnValue(false);
    document.dispatchEvent(new Event("visibilitychange"));
    await new Promise((r) => setTimeout(r, 20));
    expect(calls).toBe(whileHidden + 1);
    hidden.mockRestore();
    unmount();
  });
});

describe("pollWait", () => {
  it("waits longer after a slow call, up to 30 s", () => {
    expect(pollWait(2000, 100)).toBe(2000);
    expect(pollWait(2000, 1000)).toBe(3000);
    expect(pollWait(2000, 60_000)).toBe(30_000);
    expect(pollWait(60_000, 60_000)).toBe(60_000);
  });

  it("keeps the floor of Main", () => {
    setPollFloor(MAIN_POLL);
    expect(pollWait(2000, 100)).toBe(MAIN_POLL);
    expect(pollWait(10_000, 100)).toBe(10_000);
    setPollFloor(0);
    expect(pollWait(2000, 100)).toBe(2000);
  });
});
