import { act, fireEvent, render } from "@testing-library/preact";

import type { HistoryPoint } from "../lib/types";
import { fmtBytes } from "../lib/format";
import {
  TimeChart,
  axisTicks,
  niceMax,
  publishCursor,
  shortDur,
  timeText,
  timeTicks,
  tipShift,
} from "./chart";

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

describe("niceMax", () => {
  it("is close above the peak and round in the unit of the label", () => {
    expect([0, 1, 22, 26, 45, 70, 90].map((v) => niceMax(v))).toEqual([1, 1, 30, 30, 50, 80, 100]);
    expect(niceMax(26.3 * 1024, true)).toBe(30 * 1024);
    expect(niceMax(700, true)).toBe(800);
    expect(niceMax(1010 * 1024, true)).toBe(1024 * 1024);
    expect(niceMax(3.2 * 1024 * 1024, true)).toBe(4 * 1024 * 1024);
  });

  it("starts the labels at the left edge and the line after them", () => {
    const c = render(
      <TimeChart points={pts} value={() => 26.3 * 1024} unit="bytes/s" bytes />,
    ).container;
    const labels = [...c.querySelectorAll(".axis-label")].slice(0, 3);
    expect(labels.map((l) => l.textContent)).toEqual(["0 B/s", "15 KiB/s", "30 KiB/s"]);
    expect(labels.map((l) => l.getAttribute("x"))).toEqual(["0", "0", "0"]);
    expect(c.querySelector(".gridline")?.getAttribute("x1")).toBe("64");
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

describe("TimeChart of the stats history", () => {
  const hour = (i: number, items: number): HistoryPoint => ({
    t: 3600 * i,
    items,
    errors: 0,
    failed: 0,
    rejected: 0,
    requests: 0,
    bytes: 0,
  });
  it("puts ticks for the step and the range", () => {
    expect(timeTicks(300).map((t) => t.label)).toEqual(["now", "-1m", "-2m", "-3m", "-4m"]);
    const day = timeTicks(24 * 60, 60);
    expect(day.map((t) => t.label)).toEqual(["now", "-6h", "-12h", "-18h"]);
    expect(day[1]?.i).toBe(24 * 60 - 1 - 360);
    expect(timeTicks(30 * 24, 3600).at(-1)?.label).toBe("-28d");
    expect([shortDur(120), shortDur(7200), shortDur(172800)]).toEqual(["2m", "2h", "2d"]);
  });

  it("shades the expired points and puts each event in its step", () => {
    const points = Array.from({ length: 25 }, (_, i) => hour(i, i));
    const c = render(
      <TimeChart
        points={points}
        value={(p) => p.items}
        unit="spans/s"
        step={3600}
        expiredBefore={3600 * 12}
        events={[{ t: 3600 * 5 + 100, kind: "reload", text: "reloaded" }]}
      />,
    ).container;
    const rect = c.querySelector(".expired rect");
    expect(rect).not.toBeNull();
    expect(Number(rect?.getAttribute("width"))).toBeGreaterThan(100);
    expect(c.querySelector(".expired title")?.textContent).toContain("Raw data expired before");
    expect(c.querySelectorAll(".ev")).toHaveLength(1);
    const none = render(
      <TimeChart
        points={points}
        value={(p) => p.items}
        unit="spans/s"
        step={3600}
        expiredBefore={0}
      />,
    ).container;
    expect(none.querySelector(".expired")).toBeNull();
  });

  it("writes the date for steps of an hour", () => {
    expect(timeText(Date.UTC(2026, 0, 2, 3, 4) / 1000, 3600)).toMatch(/Jan/);
    expect(timeText(Date.now() / 1000, 1)).not.toMatch(/Jan|Feb|Dec/);
  });
});
