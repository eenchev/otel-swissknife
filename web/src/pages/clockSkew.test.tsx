import { fireEvent, render, screen } from "@testing-library/preact";

import { ClockSkew, fmtOffset, type SkewReport } from "./clockSkew";

const report: SkewReport = {
  settings: { future_tolerance: "2s", max_delay: "5m0s" },
  no_time: 3,
  overflow: 0,
  sources: [
    {
      signal: "traces",
      service: "checkout",
      status: "ahead",
      items: 10,
      ahead: 4,
      late: 0,
      min_offset_ms: -12_000,
      max_offset_ms: 50,
      avg_offset_ms: -3000,
      example: "GET /pay",
      last_seen: new Date().toISOString(),
    },
  ],
};

describe("ClockSkew", () => {
  it("lists the sources and applies the settings", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        return Promise.resolve(new Response(JSON.stringify(report)));
      }),
    );
    render(<ClockSkew signal="traces" live={false} />);
    await screen.findByText("checkout");
    expect(screen.getByText("12.0 s ahead")).toBeTruthy();
    expect(screen.getByText(/3 items without a time/)).toBeTruthy();
    fireEvent.input(screen.getByLabelText(/Max delay/), { target: { value: "10m" } });
    fireEvent.click(screen.getByText("Apply"));
    fireEvent.click(screen.getByText("Clear"));
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "DELETE")).toBe(true);
    });
    const put = calls.find((c) => c.init?.method === "PUT");
    expect(JSON.parse((put?.init?.body as string | undefined) ?? "{}")).toEqual({
      future_tolerance: "2s",
      max_delay: "10m",
    });
  });

  it("formats offsets", () => {
    expect(fmtOffset(250)).toBe("250 ms old");
    expect(fmtOffset(-90_000)).toBe("1.5 min ahead");
  });
});
