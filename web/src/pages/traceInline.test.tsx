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

  it("shows the count of logs on a span in its own tab", async () => {
    const log: CapturedItem = { ...CHILD, seq: 99, signal: "logs", item: { span_id: "b" } };
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ items: [ROOT, CHILD, log] })))),
    );
    render(<ItemDetail r={CHILD} capture={CAPTURE} onTrace={() => undefined} />);
    expect(await screen.findByText("Logs (1)")).toBeTruthy();
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.queryByText(/Logs of this trace/)).toBeNull();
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

describe("service map and logs in the detail panel", () => {
  const PAY: CapturedItem = { ...span("c", "b", 30, 10), service: "payment", error: true };
  const LOG: CapturedItem = {
    ...CHILD,
    seq: 99,
    signal: "logs",
    name: "card declined",
    item: { span_id: "c" },
  };

  function stubAll(): void {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(new Response(JSON.stringify({ items: [ROOT, CHILD, PAY, LOG] }))),
      ),
    );
  }

  it("draws the service map of the trace", async () => {
    stubAll();
    render(<ItemDetail r={CHILD} capture={CAPTURE} onTrace={() => undefined} />);
    fireEvent.click(await screen.findByText("Trace (3)"));
    fireEvent.click(await screen.findByText("Service map"));
    expect(screen.getByLabelText("Service map of this trace")).toBeTruthy();
    expect(screen.getByText("svc → payment: 1 call · 10.0 ms, 1 error")).toBeTruthy();
    expect(screen.getByText("1 span · 1 error")).toBeTruthy();
    fireEvent.click(screen.getByText("Waterfall"));
    expect(screen.getByTitle("span a")).toBeTruthy();
  });

  it("has a Logs tab that opens the span of a log", async () => {
    stubAll();
    render(<ItemDetail r={CHILD} capture={CAPTURE} onTrace={() => undefined} />);
    fireEvent.click(await screen.findByText("Logs (1)"));
    expect((await screen.findByText("Open in Logs")).getAttribute("href")).toBe(
      "#/logs?tab=captures&trace=t1",
    );
    fireEvent.click(await screen.findByText("card declined"));
    expect(await screen.findByText("payment · span c")).toBeTruthy();
  });

  it("shows an empty Logs tab", async () => {
    stub();
    render(<ItemDetail r={CHILD} capture={CAPTURE} onTrace={() => undefined} />);
    fireEvent.click(await screen.findByText("Logs (0)"));
    expect(await screen.findByText("No logs of this trace are captured.")).toBeTruthy();
  });
});
