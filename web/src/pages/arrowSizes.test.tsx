import { fireEvent, render, screen } from "@testing-library/preact";

import type { ArrowReport, ArrowSizeRow } from "../lib/arrowTypes";
import { ArrowSizes, larger, saved } from "./arrowSizes";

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
  streams: { open: 2, max: 32, refused: 3 },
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
    expect(
      screen.getByText(
        "Receiver streams: 2 open of at most 32 · 3 refused because the limit was reached.",
      ),
    ).toBeTruthy();
    expect(calls[0]?.url).toContain("/arrow?signal=traces");
    fireEvent.click(screen.getByText("Clear"));
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "DELETE")).toBe(true);
    });
  });

  it("explains how to turn Arrow on", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify({ rows: [], streams: { open: 0, max: 0, refused: 0 } })),
        ),
      ),
    );
    render(<ArrowSizes signal="logs" live={false} />);
    expect(await screen.findByText(/No Arrow data yet/)).toBeTruthy();
    expect(screen.getByText("Receiver streams: 0 open (no limit).")).toBeTruthy();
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
    expect(saved({ ...row, arrow_bytes: 1250 })).toBe("150.0% more");
    expect(larger(row)).toBe(false);
    expect(larger({ ...row, arrow_bytes: 1250 })).toBe(true);
  });

  it("explains when Arrow is larger than OTLP zstd", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify({ ...report, rows: [{ ...row, arrow_bytes: 1250 }] })),
        ),
      ),
    );
    render(<ArrowSizes signal="traces" live={false} />);
    expect(await screen.findByText("150.0% more")).toBeTruthy();
    expect(screen.getByText(/Arrow is larger than OTLP zstd here/)).toBeTruthy();
  });
});
