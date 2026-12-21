import { fireEvent, render, screen } from "@testing-library/preact";

import { setMain } from "../lib/features";
import { cause, type DupReport, type DupSource, Duplicates } from "./duplicates";

const src: DupSource = {
  signal: "traces",
  service: "checkout",
  items: 10,
  duplicates: 5,
  same_request: 0,
  example: "GET /pay",
  last_seen: new Date().toISOString(),
};

const report: DupReport = {
  settings: { window: "1m0s", max_items: 200000 },
  remembered: 5,
  forgotten: 2,
  overflow: 0,
  sources: [src, { ...src, service: "cart", duplicates: 0 }],
};

describe("Duplicates", () => {
  it("lists the sources and applies the settings", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        return Promise.resolve(new Response(JSON.stringify(report)));
      }),
    );
    render(<Duplicates signal="traces" live={false} />);
    await screen.findByText("checkout");
    expect(screen.getByText("50.0%")).toBeTruthy();
    expect(screen.getByText(/forgotten early/)).toBeTruthy();
    fireEvent.input(screen.getByLabelText(/Window/), { target: { value: "5m" } });
    fireEvent.click(screen.getByText("Apply"));
    fireEvent.click(screen.getByText("Clear"));
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "DELETE")).toBe(true);
    });
    const put = calls.find((c) => c.init?.method === "PUT");
    expect(JSON.parse((put?.init?.body as string | undefined) ?? "{}")).toEqual({
      window: "5m",
      max_items: 200000,
    });
  });

  it("shows a settings error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) =>
        Promise.resolve(
          init?.method === "PUT"
            ? new Response(JSON.stringify({ error: "bad window" }), { status: 400 })
            : new Response(JSON.stringify({ ...report, sources: [] })),
        ),
      ),
    );
    render(<Duplicates signal="logs" live={false} />);
    fireEvent.click(await screen.findByText("Apply"));
    await screen.findByText(/bad window/);
    expect(screen.getByText("No items yet.")).toBeTruthy();
  });

  it("shows the settings of the analyzers read-only on Main, with Clear", async () => {
    setMain(true);
    vi.stubGlobal("fetch", () => Promise.resolve(new Response(JSON.stringify(report))));
    render(<Duplicates signal="traces" live={false} />);
    await screen.findByText("checkout");
    expect(screen.queryByText("Apply")).toBeNull();
    expect(screen.getByText("Clear")).toBeTruthy(); // a clear of the view of Main
    expect(screen.getByText("Set in the analyzer config")).toBeTruthy();
    expect(screen.getByLabelText<HTMLInputElement>(/Window/).readOnly).toBe(true);
    setMain(false);
  });

  it("tells the cause", () => {
    expect(cause({ ...src, duplicates: 0 })).toBe("");
    expect(cause(src)).toBe("in later requests");
    expect(cause({ ...src, same_request: 5 })).toBe("in one request");
    expect(cause({ ...src, same_request: 2 })).toBe("in one request and in later requests");
  });
});
