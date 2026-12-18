import { render, screen } from "@testing-library/preact";
import type { JSX } from "preact";
import { describe, expect, it } from "vitest";

import { usePoll } from "./hooks";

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
});
