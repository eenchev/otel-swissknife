import type { CapturedItem } from "../lib/types";
import { render, screen } from "@testing-library/preact";

import { Exemplars } from "./itemDetail";
import { traceHref } from "./trace";

describe("Exemplars", () => {
  it("links each exemplar to its trace and span", () => {
    render(
      <Exemplars
        list={[{ time: "t1", value: 3, trace_id: "abc", span_id: "def" }, { value: 1 }]}
      />,
    );
    const link = screen.getByText("abc");
    expect(link.getAttribute("href")).toBe("#/trace?id=abc&span=def");
    expect(screen.getByText("no trace")).toBeTruthy();
    expect(screen.getByText("Exemplars (2)")).toBeTruthy();
  });

  it("shows nothing without exemplars", () => {
    const { container } = render(<Exemplars list={[]} />);
    expect(container.innerHTML).toBe("");
    expect(traceHref("x")).toBe("#/trace?id=x");
  });
});

describe("item detail summary", () => {
  it("shows the service and the main fields as chips", async () => {
    const { summaryOf } = await import("./itemDetail");
    const r = { signal: "traces", service: "payment" } as CapturedItem;
    const chips = summaryOf(r, [
      { key: "name", text: "GET" },
      { key: "duration", text: "90 ms" },
      { key: "status", text: "ERROR", bad: true },
    ]);
    expect(chips.map((c) => c.key)).toEqual(["service", "duration", "status"]);
  });
});
