import { fireEvent, render, screen } from "@testing-library/preact";

import type { CaptureInfo, CapturedItem } from "../lib/types";
import { ItemDetail } from "./itemDetail";

function span(id: string, parent: string, startMs: number, durMs: number): CapturedItem {
  const t = (ms: number): string => new Date(Date.UTC(2026, 0, 1) + ms).toISOString();
  return {
    seq: startMs + 1,
    signal: "traces",
    captured: t(0),
    service: "svc",
    name: "span " + id,
    type: "server",
    trace_id: "t1",
    item: {
      span_id: id,
      parent_span_id: parent,
      start_time: t(startMs),
      end_time: t(startMs + durMs),
    },
    resource: {},
    scope: {},
  };
}

const ROOT = span("a", "", 0, 100);
const CHILD = span("b", "a", 20, 30);
const CAPTURE = { id: "tail-traces" } as CaptureInfo;

function stub(): void {
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve(
        new Response(JSON.stringify(url.includes("/traces/") ? { items: [ROOT, CHILD] } : {})),
      ),
    ),
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("trace view in the detail panel", () => {
  it("shows the trace, selects the item's span and goes back with Escape", async () => {
    stub();
    render(<ItemDetail r={CHILD} capture={CAPTURE} onTrace={() => undefined} />);
    fireEvent.click(screen.getByText("trace"));
    await screen.findByText(/2 spans/);
    // The item's span is open below the waterfall.
    expect(screen.getByText("svc · span b")).toBeTruthy();
    expect(screen.getByText("Full trace page").getAttribute("href")).toBe("#/trace?id=t1&span=b");
    fireEvent.click(screen.getByTitle("span a"));
    expect(screen.getByText("svc · span a")).toBeTruthy();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.getByText("Span attributes")).toBeTruthy();
    expect(screen.queryByText("Full trace page")).toBeNull();
  });

  it("has no trace view for an item without a trace", () => {
    stub();
    render(
      <ItemDetail
        r={{ ...ROOT, trace_id: undefined }}
        capture={CAPTURE}
        onTrace={() => undefined}
      />,
    );
    expect(screen.queryByText("trace")).toBeNull();
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.getByText("Copy link to this item")).toBeTruthy();
    expect(screen.queryByText("Filter list by trace")).toBeNull();
  });
});
