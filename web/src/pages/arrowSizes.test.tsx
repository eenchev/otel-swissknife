import { fireEvent, render, screen } from "@testing-library/preact";

import type { ArrowReport, ArrowSizeRow } from "../lib/arrowTypes";
import { ArrowSizes, saved } from "./arrowSizes";

const row: ArrowSizeRow = {
  side: "destination",
  name: "arrow-out",
  signal: "traces",
  batches: 3,
  arrow_bytes: 250,
  otlp_bytes: 1000,
  otlp_zstd_bytes: 500,
  ratio: 4,
  ratio_zstd: 2,
};

const report: ArrowReport = {
  rows: [
    {
      ...row,
      side: "receiver",
      name: "",
      ratio: 0,
      ratio_zstd: 0,
      otlp_bytes: 0,
      otlp_zstd_bytes: 0,
      arrow_bytes: 0,
    },
    row,
  ],
};

describe("ArrowSizes", () => {
  it("shows the sizes side by side and clears them", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        return Promise.resolve(new Response(JSON.stringify(report)));
      }),
    );
    render(<ArrowSizes signal="traces" live={false} />);
    await screen.findByText("arrow-out");
    expect(screen.getByText("Arrow receiver")).toBeTruthy();
    expect(screen.getByText("4.00×")).toBeTruthy();
    expect(screen.getByText("2.00×")).toBeTruthy();
    expect(screen.getByText("50.0%")).toBeTruthy();
    expect(calls[0]?.url).toContain("/arrow?signal=traces");
    fireEvent.click(screen.getByText("Clear"));
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "DELETE")).toBe(true);
    });
  });

  it("explains how to turn Arrow on", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ rows: [] })))),
    );
    render(<ArrowSizes signal="logs" live={false} />);
    expect(await screen.findByText(/No Arrow data yet/)).toBeTruthy();
  });

  it("shows an error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(new Response(JSON.stringify({ error: "down" }), { status: 500 })),
      ),
    );
    render(<ArrowSizes signal="logs" live={false} />);
    expect(await screen.findByText(/down/)).toBeTruthy();
  });

  it("computes the saved part", () => {
    expect(saved(row)).toBe("50.0%");
    expect(saved({ ...row, otlp_zstd_bytes: 0 })).toBe("–");
  });
});
