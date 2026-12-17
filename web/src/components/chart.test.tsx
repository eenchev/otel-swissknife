import { act, fireEvent, render } from "@testing-library/preact";

import type { HistoryPoint } from "../lib/types";
import { TimeChart, publishCursor } from "./chart";

const pts = [1, 2, 3, 4, 5].map((t) => ({ t, items: t }) as unknown as HistoryPoint);

function chart(): Element {
  return render(
    <TimeChart points={pts} value={(p) => (p as unknown as { items: number }).items} unit="x" />,
  ).container;
}

describe("TimeChart cursor", () => {
  it("shows the line of another chart, without a tooltip", () => {
    const c = chart();
    expect(c.querySelector(".cross")).toBeNull();
    void act(() => {
      publishCursor(2);
    });
    expect(c.querySelector(".cross")).not.toBeNull();
    expect(c.querySelector(".tooltip")).toBeNull();
    void act(() => {
      publishCursor(null);
    });
    expect(c.querySelector(".cross")).toBeNull();
  });

  it("tells the other charts where the pointer is", () => {
    const a = chart();
    const b = chart();
    const svg = a.querySelector("svg") as SVGElement;
    svg.getBoundingClientRect = () => ({ left: 0, width: 800 }) as DOMRect;
    fireEvent.mouseMove(svg, { clientX: 400 });
    expect(a.querySelector(".tooltip")).not.toBeNull();
    expect(b.querySelector(".cross")).not.toBeNull();
    expect(b.querySelector(".tooltip")).toBeNull();
    fireEvent.mouseLeave(svg);
    expect(b.querySelector(".cross")).toBeNull();
  });
});
