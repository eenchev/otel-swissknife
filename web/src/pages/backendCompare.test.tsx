import { fireEvent, render, screen } from "@testing-library/preact";

import type { CompareResult } from "../lib/compareTypes";
import { BackendCompare } from "./backendCompare";

const result: CompareResult = {
  signal: "traces",
  items: 10,
  requests: 2,
  skipped: 5,
  duration_ms: 12.5,
  at: "2026-12-20T10:00:00Z",
  differences: ["backend accepted 10 items, vendor accepted 0."],
  destinations: [
    {
      name: "backend",
      protocol: "grpc",
      ok: 2,
      partial: 0,
      failed: 0,
      accepted: 10,
      rejected: 0,
      latency_ms: { avg: 3, p50: 3, max: 4 },
      codes: [{ value: "OK", count: 2 }],
      errors: [],
    },
    {
      name: "vendor",
      protocol: "http/protobuf",
      ok: 0,
      partial: 0,
      failed: 2,
      accepted: 0,
      rejected: 10,
      latency_ms: { avg: 5, p50: 5, max: 6 },
      codes: [{ value: "400", count: 2 }],
      errors: [{ value: "bad attribute", count: 2 }],
    },
  ],
};

const dest = (name: string, signals: string[]): object => ({ config: { name, signals } });

function stub(answer: Response): { url: string; init?: RequestInit }[] {
  const calls: { url: string; init?: RequestInit }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init?: RequestInit) => {
      calls.push({ url, init });
      if (url.includes("/compare")) {
        return Promise.resolve(answer.clone());
      }
      if (url.includes("/destinations")) {
        const ds = [
          dest("backend", ["traces"]),
          dest("vendor", ["traces", "logs"]),
          dest("logs", ["logs"]),
        ];
        return Promise.resolve(new Response(JSON.stringify({ destinations: ds })));
      }
      return Promise.resolve(new Response(JSON.stringify({ captures: [] })));
    }),
  );
  return calls;
}

describe("BackendCompare", () => {
  it("sends to the destinations of the signal and shows the answers", async () => {
    const calls = stub(new Response(JSON.stringify(result)));
    render(<BackendCompare signal="traces" />);
    await screen.findByLabelText("vendor");
    expect(screen.queryByLabelText("logs")).toBeNull();
    fireEvent.click(screen.getByText("Compare backends", { selector: "button" }));
    await screen.findByText("backend accepted 10 items, vendor accepted 0.");
    expect(screen.getByText("bad attribute")).toBeTruthy();
    expect(screen.getByText(/5 older items not sent/)).toBeTruthy();
    expect(screen.getAllByText("failed").length).toBeGreaterThan(0);
    const post = calls.find((c) => c.init?.method === "POST");
    expect(JSON.parse((post?.init?.body as string | undefined) ?? "{}")).toMatchObject({
      capture: "tail-traces",
      destinations: ["backend", "vendor"],
      limit: 1000,
      batch_size: 100,
    });
  });

  it("needs 2 destinations and shows an error", async () => {
    stub(new Response(JSON.stringify({ error: "give 2 to 8 destinations" }), { status: 400 }));
    render(<BackendCompare signal="traces" />);
    fireEvent.click(await screen.findByLabelText("vendor"));
    const button = screen.getByText("Compare backends", { selector: "button" });
    expect((button as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByLabelText("vendor"));
    fireEvent.input(screen.getByLabelText(/Items per request/), { target: { value: "5" } });
    fireEvent.click(button);
    await screen.findByText(/give 2 to 8/);
  });

  it("says when the answers are the same", async () => {
    stub(new Response(JSON.stringify({ ...result, differences: [], skipped: 0 })));
    render(<BackendCompare signal="traces" />);
    await screen.findByLabelText("vendor");
    fireEvent.click(screen.getByText("Compare backends", { selector: "button" }));
    await screen.findByText("The destinations gave the same answers.");
  });
});
