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

  it("publishes the settings to the analyzers on Main, with Clear", async () => {
    setMain(true);
    const puts: { url: string; body: unknown }[] = [];
    const desired = {
      role: "analyzer",
      cluster: {
        version: 4,
        scope: "analyzer-cluster",
        settings: { limits: { max_attributes: 9 } },
      },
      overrides: {},
      instances: [],
      editor: true,
      traffic_editor: false,
    };
    vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
      if (init?.method === "PUT") {
        puts.push({ url, body: JSON.parse(init.body as string) });
        return Promise.resolve(
          new Response(
            JSON.stringify({ ...desired.cluster, version: 5, revision: "8117cfab0434" }),
          ),
        );
      }
      const body = url.includes("/cluster/analyzer-settings") ? desired : report;
      return Promise.resolve(new Response(JSON.stringify(body)));
    });
    render(<Duplicates signal="traces" live={false} />);
    await screen.findByText("checkout");
    expect(screen.getByText("Clear")).toBeTruthy(); // a clear of the view of Main
    fireEvent.input(screen.getByLabelText(/Window/), { target: { value: "2m" } });
    await vi.waitFor(async () => {
      // Until the page has the version of the analyzer settings, Publish says so.
      fireEvent.click(screen.getByText("Publish to analyzers"));
      await screen.findByText(/Published revision 8117cfab/, undefined, { timeout: 100 });
    });
    expect(puts[0]?.url).toContain("/cluster/analyzer-settings");
    // The other fields of the analyzer settings stay.
    expect(puts[0]?.body).toEqual({
      version: 4,
      settings: { limits: { max_attributes: 9 }, duplicates: { window: "2m", max_items: 200000 } },
    });
    setMain(false);
  });

  it("tells the cause", () => {
    expect(cause({ ...src, duplicates: 0 })).toBe("");
    expect(cause(src)).toBe("in later requests");
    expect(cause({ ...src, same_request: 5 })).toBe("in one request");
    expect(cause({ ...src, same_request: 2 })).toBe("in one request and in later requests");
  });
});
