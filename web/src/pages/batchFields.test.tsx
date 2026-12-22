import { fireEvent, render, screen } from "@testing-library/preact";

import type { Batch, BatchRecord } from "../lib/batchTypes";
import type { RequestInfo } from "../lib/types";
import { BatchFields, cleanBatch } from "./batchFields";
import { DestBatches, idList } from "./destBatches";
import { DestAnswers } from "./requests";

describe("cleanBatch", () => {
  it("drops empty limits", () => {
    expect(cleanBatch(undefined)).toBeUndefined();
    expect(cleanBatch({ enabled: true, max_items: 0, max_bytes: "", timeout: "" })).toEqual({
      enabled: true,
    });
    expect(cleanBatch({ enabled: true, max_items: 10, max_bytes: "1MiB", timeout: "1s" })).toEqual({
      enabled: true,
      max_items: 10,
      max_bytes: "1MiB",
      timeout: "1s",
    });
  });
});

describe("BatchFields", () => {
  it("turns batching on and sets the limits", () => {
    let b: Batch | undefined;
    const { rerender } = render(
      <BatchFields
        batch={b}
        onChange={(v) => {
          b = v;
        }}
      />,
    );
    fireEvent.click(screen.getByLabelText(/batch requests/));
    expect(b).toEqual({ enabled: true });
    rerender(
      <BatchFields
        batch={b}
        onChange={(v) => {
          b = v;
        }}
      />,
    );
    fireEvent.input(screen.getByLabelText(/Max items/), { target: { value: "100" } });
    expect(b?.max_items).toBe(100);
    fireEvent.input(screen.getByLabelText(/Max size/), { target: { value: "1MiB" } });
    expect(b?.max_bytes).toBe("1MiB");
    fireEvent.input(screen.getByLabelText(/Timeout/), { target: { value: "1s" } });
    expect(b?.timeout).toBe("1s");
  });
});

const batch: BatchRecord = {
  id: 7,
  requests: 3,
  items: 9,
  bytes: 2048,
  signal: "traces",
  request_ids: [1, 2, 3, 4, 5, 6],
  result: { state: "partial", code: "OK", latency_ms: 3.2, attempts: 2, rejected: 1, error: "bad" },
};

describe("DestBatches", () => {
  it("lists the batches with the backend answer", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ batches: [batch] })))),
    );
    const onClose = vi.fn();
    render(<DestBatches name="main" onClose={onClose} />);
    await screen.findByText("#7");
    expect(screen.getByText(/1 items rejected/)).toBeTruthy();
    expect(screen.getByText("#1, #2, #3, #4, #5 +1")).toBeTruthy();
    fireEvent.click(screen.getByLabelText("Close"));
    expect(onClose).toHaveBeenCalled();
  });

  it("says when there is no batch", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ batches: [] })))),
    );
    render(<DestBatches name="main" onClose={vi.fn()} />);
    await screen.findByText("No batch sent yet.");
  });

  it("shortens long id lists", () => {
    expect(idList([1, 2])).toBe("#1, #2");
  });
});

describe("DestAnswers", () => {
  const req: RequestInfo = {
    id: 1,
    signal: "traces",
    received: new Date().toISOString(),
    transport: "grpc",
    items: 2,
    bytes: 10,
    status: "ok",
    destinations: [
      {
        destination: "main",
        state: "ok",
        attempts: 1,
        batch: { id: 7, requests: 3, items: 9, bytes: 2048 },
      },
    ],
  };
  it("shows the batch of each answer", () => {
    render(<DestAnswers r={req} />);
    expect(screen.getByText(/answer to batch #7: 3 requests, 9 items/)).toBeTruthy();
  });
  it("says when nothing was forwarded", () => {
    render(<DestAnswers r={{ ...req, destinations: [] }} />);
    expect(screen.getByText(/Not forwarded/)).toBeTruthy();
  });
  it("says on Main that the answers did not arrive yet, or are lost", () => {
    const { rerender } = render(
      <DestAnswers r={{ ...req, status: "pending", destinations: [] }} />,
    );
    expect(screen.getByText(/Waiting for the backend answers/)).toBeTruthy();
    rerender(<DestAnswers r={{ ...req, status: "unknown", destinations: [] }} />);
    expect(screen.getByText(/Not known/)).toBeTruthy();
  });
});
