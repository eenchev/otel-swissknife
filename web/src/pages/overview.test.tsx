import { render, screen, waitFor } from "@testing-library/preact";

import type { ReceiverStatus, SignalSummary } from "../lib/types";
import { Overview, Receivers, SignalCard, enabled } from "./overview";

function rec(kind: string, running: boolean, error?: string): ReceiverStatus {
  return { kind, running, error, config: { listen: "", max_request_mib: 16 } };
}

describe("enabled", () => {
  it("is true for a running or a failed receiver", () => {
    expect(enabled(rec("grpc", true))).toBe(true);
    expect(enabled(rec("http", false, "bind: address in use"))).toBe(true);
    expect(enabled(rec("arrow", false))).toBe(false);
  });
});

describe("Receivers", () => {
  it("shows only the receivers that are on", () => {
    render(
      <Receivers
        receivers={[rec("grpc", true), rec("kafka", false), rec("http", false, "boom")]}
      />,
    );
    expect(screen.getByText("OTLP/gRPC")).toBeTruthy();
    expect(screen.getByText("OTLP/HTTP")).toBeTruthy();
    expect(screen.getByText("boom")).toBeTruthy();
    expect(screen.queryByText("Kafka")).toBeNull();
  });

  it("tells when no receiver is on", () => {
    render(<Receivers receivers={[rec("arrow", false)]} />);
    expect(screen.getByText("No receiver is on.")).toBeTruthy();
  });
});

describe("SignalCard", () => {
  it("puts each stat label and value in its own one-line cell", () => {
    const s: SignalSummary = {
      signal: "metrics",
      item_noun: "data points",
      items_per_sec: 4,
      requests_per_sec: 1,
      items: 1216,
      error_items: 0,
      rejected: 0,
      bytes: 1024,
      history: [],
    };
    const { container } = render(<SignalCard s={s} />);
    const labels = [...container.querySelectorAll(".signal-stats .label")].map(
      (e) => e.textContent,
    );
    const values = [...container.querySelectorAll(".signal-stats .value")].map(
      (e) => e.textContent,
    );
    expect(labels).toEqual(["data points/s", "requests/s", "total"]);
    expect(values).toEqual(["4", "1", "1,216"]);
  });
});

describe("Overview tiles", () => {
  it("puts Manage in the head of each tile, after the other controls", async () => {
    const data = {
      mode: "primary",
      inspection: { dropped: 0 },
      signals: [],
      destinations: [],
      receivers: [rec("grpc", true)],
      captures: [],
    };
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          new Response(JSON.stringify(url.includes("/map") ? { flows: [], overflow: 0 } : data)),
        ),
      ),
    );
    const { container } = render(<Overview live={false} />);
    await waitFor(() => {
      expect(screen.getAllByText("Manage")).toHaveLength(3);
    });
    const heads = [...container.querySelectorAll(".card > .head")].filter((h) =>
      h.textContent.includes("Manage"),
    );
    expect(heads.map((h) => h.querySelector("h2")?.textContent)).toEqual([
      "Destinations",
      "Receivers",
      "Captures",
    ]);
    for (const h of heads) {
      expect(h.lastElementChild?.classList.contains("head-act")).toBe(true);
    }
    vi.unstubAllGlobals();
  });

  it("lists the destinations in short: name, counts and health", async () => {
    const dest = {
      config: { name: "tempo", primary: true, signals: ["traces"], type: "otlp", endpoint: "x" },
      health: "failing",
      sent_requests: 12,
      failed_requests: 3,
    };
    const data = {
      mode: "primary",
      inspection: { dropped: 0 },
      signals: [],
      destinations: [dest],
      receivers: [],
      captures: [],
    };
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          new Response(JSON.stringify(url.includes("/map") ? { flows: [], overflow: 0 } : data)),
        ),
      ),
    );
    render(<Overview live={false} />);
    expect(await screen.findByText("12 sent · 3 failed")).toBeTruthy();
    expect(screen.getByText("failing")).toBeTruthy();
    // The full table with the queue and latency columns is on the Pipeline page.
    expect(screen.queryByText("Avg latency")).toBeNull();
    vi.unstubAllGlobals();
  });
});
