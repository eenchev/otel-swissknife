import { act, fireEvent, render } from "@testing-library/preact";

import type { HistoryPoint } from "../lib/types";
import { fmtBytes } from "../lib/format";
import { TimeChart, axisTicks, publishCursor, tipShift } from "./chart";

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

describe("TimeChart overlays and events", () => {
  const full = [1, 2, 3, 4, 5].map(
    (t) => ({ t, items: t, errors: 1, failed: 0, rejected: 2 }) as unknown as HistoryPoint,
  );
  const overlays = [
    { name: "errors/s", value: (p: HistoryPoint) => p.errors, cls: "bad" as const },
    { name: "dropped/s", value: (p: HistoryPoint) => p.rejected, cls: "warn" as const },
  ];
  const events = [
    { t: 2, kind: "down", text: "main down: boom" },
    { t: 99, kind: "reload", text: "outside the window" },
  ];

  it("draws one line per overlay and a mark per event in the window", () => {
    const c = render(
      <TimeChart
        points={full}
        value={(p) => p.items}
        unit="x"
        overlays={overlays}
        events={events}
      />,
    ).container;
    expect(c.querySelectorAll(".line.overlay")).toHaveLength(2);
    expect(c.querySelectorAll(".ev")).toHaveLength(1);
    expect(c.querySelector(".ev.bad title")?.textContent).toBe("main down: boom");
  });

  it("lists every series and the near events in the tooltip", () => {
    const c = render(
      <TimeChart
        points={full}
        value={(p) => p.items}
        unit="x"
        overlays={overlays}
        events={events}
      />,
    ).container;
    const svg = c.querySelector("svg") as SVGElement;
    svg.getBoundingClientRect = () => ({ left: 0, width: 800 }) as DOMRect;
    fireEvent.mouseMove(svg, { clientX: 0 });
    const tip = c.querySelector(".tooltip")?.textContent ?? "";
    expect(tip).toContain("errors/s");
    expect(tip).toContain("dropped/s");
    expect(tip).toContain("main down: boom");
    expect(tip).not.toContain("outside the window");
  });

  it("opens the tooltip toward the middle near an edge", () => {
    expect(tipShift(0.1)).toBe("translate(0%, -110%)");
    expect(tipShift(0.5)).toBe("translate(-50%, -110%)");
    expect(tipShift(0.9)).toBe("translate(-100%, -110%)");
  });

  it("puts the time in its own element, after the value", () => {
    const c = render(<TimeChart points={full} value={(p) => p.items} unit="spans/s" />).container;
    const svg = c.querySelector("svg") as SVGElement;
    svg.getBoundingClientRect = () => ({ left: 0, width: 800 }) as DOMRect;
    fireEvent.mouseMove(svg, { clientX: 0 });
    expect(c.querySelector(".tooltip > b + .tip-time")).not.toBeNull();
  });
});

describe("TimeChart width", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("uses fewer units on a phone, so the text stays readable", () => {
    expect(chart().querySelector("svg")?.getAttribute("viewBox")).toBe("0 0 800 160");
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("max-width") }));
    expect(chart().querySelector("svg")?.getAttribute("viewBox")).toBe("0 0 400 160");
  });
});

describe("axisTicks", () => {
  it("leaves out a half label that rounds to the same text as another", () => {
    expect(axisTicks(1, (v) => fmtBytes(v) + "/s").map((t) => t.label)).toEqual([
      "0 B/s",
      "",
      "1 B/s",
    ]);
    expect(axisTicks(10, (v) => fmtBytes(v)).map((t) => t.label)).toEqual(["0 B", "5 B", "10 B"]);
  });
});
