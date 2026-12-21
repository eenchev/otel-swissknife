import { render, screen } from "@testing-library/preact";

import type { IngestStatus } from "../lib/ingestTypes";
import { IngestStatusCard, weakText } from "./ingestStatus";

const base: IngestStatus = {
  role: "ingestor",
  published: 12,
  published_bytes: 2048,
  publish_failed: 1,
  too_large: 0,
  offloaded_payloads: 0,
  publish_seconds_total: 0.1,
  by_protocol: { jaeger_udp: { published: 0, failed: 1 }, otlp_grpc: { published: 12, failed: 0 } },
  consumed: 0,
  duplicates: 0,
  invalid: 0,
  handle_failed: 0,
  commits: 0,
  commit_failed: 0,
  archived_objects: 0,
  archived_bytes: 0,
  archive_failed: 0,
  source_commits: 3,
  last_error: "kafka: not enough replicas",
  topics: [
    { topic: "t.traces", replication_factor: 1, min_insync_replicas: 1, weak: true },
    { topic: "t.logs", replication_factor: 3, min_insync_replicas: 2, weak: false },
  ],
};

function stub(s: IngestStatus): void {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => Promise.resolve(new Response(JSON.stringify(s)))),
  );
}

describe("IngestStatusCard", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows the ingestor counters by protocol", async () => {
    stub(base);
    render(<IngestStatusCard live={false} />);
    await screen.findByText("jaeger_udp");
    expect(screen.getByText("ingestor")).toBeTruthy();
    expect(screen.getByText("otlp_grpc")).toBeTruthy();
    expect(screen.getByText("Last error: kafka: not enough replicas")).toBeTruthy();
    expect(screen.getByText(/Weak internal topics: t.traces/)).toBeTruthy();
  });

  it("shows the worker counters", async () => {
    stub({ ...base, role: "worker", consumed: 7, last_error: undefined, topics: [] });
    render(<IngestStatusCard live={false} />);
    await screen.findByText("consumed events");
    expect(screen.getByText("archived objects")).toBeTruthy();
    expect(screen.queryByText("jaeger_udp")).toBeNull();
  });

  it("shows nothing in standalone mode", async () => {
    stub({ ...base, role: "standalone" });
    const { container } = render(<IngestStatusCard live={false} />);
    await vi.waitFor(() => {
      expect(fetch).toHaveBeenCalled();
    });
    expect(container.textContent).toBe("");
  });
});

describe("weakText", () => {
  it("is empty when every topic is strong", () => {
    expect(weakText({ ...base, topics: [] })).toBe("");
  });

  it("names the missing topics", () => {
    const topics = [{ topic: "t.logs", replication_factor: 0, min_insync_replicas: 0, weak: true }];
    expect(weakText({ ...base, topics })).toBe(
      "Missing internal topics: t.logs. Create them before you send data.",
    );
  });
});
