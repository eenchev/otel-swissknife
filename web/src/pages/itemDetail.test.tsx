import type { CapturedItem } from "../lib/types";
import { fireEvent, render, screen } from "@testing-library/preact";

import { Exemplars, FieldValue, ItemTitle } from "./itemDetail";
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

describe("ItemTitle", () => {
  it("cuts a long message, shows it all on a click, and copies a log message", () => {
    const write = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { clipboard: { writeText: write } });
    const long = "stock too low for order 5629 ".repeat(8);
    render(<ItemTitle name={long} copy />);
    const h = screen.getByRole("heading");
    expect(h.className).toBe("cut");
    expect(h.getAttribute("title")).toBe(long);
    fireEvent.click(h);
    expect(h.className).toBe("full");
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(write).toHaveBeenCalledWith(long);
    vi.unstubAllGlobals();
  });

  it("has no Copy button for a span name", () => {
    render(<ItemTitle name="GET /api/cart" copy={false} />);
    expect(screen.queryByRole("button", { name: "Copy" })).toBeNull();
  });
});

describe("FieldValue", () => {
  it("links the trace id and span id of a log record to the trace", () => {
    const r = { signal: "logs", trace_id: "t1" } as CapturedItem;
    render(
      <>
        <FieldValue r={r} f={{ key: "trace_id", text: "t1" }} />
        <FieldValue r={r} f={{ key: "span_id", text: "s1" }} />
        <FieldValue r={r} f={{ key: "body", text: "hello" }} />
      </>,
    );
    expect(screen.getByText("t1").getAttribute("href")).toBe("#/trace?id=t1");
    expect(screen.getByText("s1").getAttribute("href")).toBe("#/trace?id=t1&span=s1");
    expect(screen.getByText("hello").tagName).not.toBe("A");
  });

  it("shows a span id as text when the item has no trace", () => {
    render(
      <FieldValue r={{ signal: "logs" } as CapturedItem} f={{ key: "span_id", text: "s1" }} />,
    );
    expect(screen.getByText("s1").tagName).not.toBe("A");
  });
});
