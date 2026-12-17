import { render } from "@testing-library/preact";
import type { CapturedItem } from "../lib/types";
import { ItemTable } from "./itemTable";

const items: CapturedItem[] = Array.from({ length: 5000 }, (_, i): CapturedItem => ({
  seq: 5000 - i,
  signal: "logs",
  captured: new Date().toISOString(),
  service: "svc",
  name: "row " + String(i),
  type: "INFO",
  item: { body: "x" },
  resource: {},
  scope: {},
}));

describe("ItemTable", () => {
  it("renders a window of a big capture, not all rows", () => {
    const t0 = performance.now();
    const { container } = render(
      <ItemTable
        items={items}
        signal="logs"
        sel={undefined}
        onOpen={vi.fn()}
        picked={new Set()}
        onPick={vi.fn()}
        onHover={vi.fn()}
      />,
    );
    const rows = container.querySelectorAll("tbody tr:not(.spacer)");
    expect(rows.length).toBeLessThan(100);
    expect(container.querySelectorAll("tr.spacer").length).toBe(1);
    // A quick check that a big capture renders fast (jsdom is slow; real browsers are faster).
    expect(performance.now() - t0).toBeLessThan(1000);
  });
});
