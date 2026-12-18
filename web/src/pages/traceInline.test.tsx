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
    // The tab shows the count of captured spans before a click.
    fireEvent.click(await screen.findByText("Trace (2)"));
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

  it("shows the counts of the other signal before a click", async () => {
    const log: CapturedItem = { ...CHILD, seq: 99, signal: "logs", item: { span_id: "b" } };
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ items: [log] })))),
    );
    render(<ItemDetail r={log} capture={CAPTURE} onTrace={() => undefined} />);
    expect(await screen.findByText("Trace (0)")).toBeTruthy();
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.getByText("Spans of this trace (0)")).toBeTruthy();
  });

  it("shows the count of logs on a span", async () => {
    const log: CapturedItem = { ...CHILD, seq: 99, signal: "logs", item: { span_id: "b" } };
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ items: [ROOT, CHILD, log] })))),
    );
    render(<ItemDetail r={CHILD} capture={CAPTURE} onTrace={() => undefined} />);
    await screen.findByText("Trace (2)");
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.getByText("Logs of this trace (1)")).toBeTruthy();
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
    expect(screen.queryByText(/^Trace/)).toBeNull();
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.getByText("Copy link to this item")).toBeTruthy();
    expect(screen.queryByText("Filter list by trace")).toBeNull();
  });
});
