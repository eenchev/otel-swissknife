import { fireEvent, render, screen } from "@testing-library/preact";

import type { LoadStatus } from "../lib/loadTypes";
import { LoadCard, defaultLoad, loadText } from "./load";

const dialog = vi.hoisted(() => ({ yes: true, asked: [] as string[] }));
vi.mock("../components/dialog", () => ({
  askConfirm: (o: { title: string }) => {
    dialog.asked.push(o.title);
    return Promise.resolve(dialog.yes);
  },
  askText: () => Promise.resolve(null),
  tell: () => Promise.resolve(),
}));

const run: LoadStatus = {
  id: "1",
  spec: { signal: "traces", route: "direct", target: { destination: "b" }, rate: 50 },
  state: "running",
  started: new Date().toISOString(),
  sent: 120,
  errors: 2,
  items: 240,
  bytes: 4096,
  rate_actual: 49.5,
  latency_avg_ms: 3.2,
  latency_max_ms: 12,
  error: "b: refused",
};

describe("LoadCard", () => {
  it("says what a load does", () => {
    expect(loadText(defaultLoad)).toBe("10 requests/s with 4 workers for 60 s");
    expect(loadText({ ...defaultLoad, duration_s: 0, requests: 5 })).toContain("for 5 requests");
    expect(loadText({ ...defaultLoad, duration_s: 0 })).toContain("for 60 s");
  });

  it("starts and stops a load run", async () => {
    const posts: { url: string; body: string }[] = [];
    dialog.yes = true;
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        if (init?.method === "POST") {
          posts.push({ url, body: init.body as string });
          return Promise.resolve(new Response(JSON.stringify(run)));
        }
        return Promise.resolve(new Response(JSON.stringify({ loads: [run] })));
      }),
    );
    render(<LoadCard body={() => ({ signal: "traces", otlp: "{}" })} target="b" live={false} />);
    await screen.findByText(/120 requests/);
    expect(screen.getByText(/49.5\/s actual/)).toBeTruthy();
    fireEvent.input(screen.getByLabelText("Rate"), { target: { value: "250" } });
    fireEvent.click(screen.getByText("Start load"));
    await vi.waitFor(() => {
      expect(posts.length).toBe(1);
    });
    fireEvent.click(screen.getByText("Stop"));
    await vi.waitFor(() => {
      expect(posts.length).toBe(2);
    });
    const body = JSON.parse(posts[0]?.body ?? "{}") as Record<string, unknown>;
    expect(body.rate).toBe(250);
    expect(body.otlp).toBe("{}");
    expect(posts[1]?.url).toContain("/loads/1/stop");
  });

  it("stops the run of its ingestor on Main", async () => {
    const stops: string[] = [];
    const loads = [
      { ...run, ingestor: "ing-1" },
      { ...run, ingestor: "ing-2" },
    ];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        if (init?.method === "POST") {
          stops.push(url);
          return Promise.resolve(new Response(JSON.stringify({ error: "gone" }), { status: 400 }));
        }
        return Promise.resolve(new Response(JSON.stringify({ loads })));
      }),
    );
    render(<LoadCard body={() => ({})} target="b" live={false} />);
    const second = (await screen.findAllByText("Stop"))[1];
    if (second) {
      fireEvent.click(second);
    }
    expect(await screen.findByText(/gone/)).toBeTruthy();
    expect(stops).toHaveLength(1);
    expect(stops[0]).toContain("/loads/1/stop?instance=ing-2");
  });
});
