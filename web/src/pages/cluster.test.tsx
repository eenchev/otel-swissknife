import { fireEvent, render, screen } from "@testing-library/preact";

import type { Instance } from "../lib/clusterTypes";
import { pipelineIngestor, setMain } from "../lib/features";
import { Cluster, healthState, instancesQuery, stateNote } from "./cluster";
import { InstanceDetail } from "./clusterDetail";

const now = new Date().toISOString();

const ingestor: Instance = {
  version: 1,
  tenant_id: "default",
  instance_id: "ing-a",
  role: "ingestor",
  boot_id: "20261221T100000Z-aaaaaa",
  app_version: "0.2.0",
  started: now,
  updated: now,
  interval_ns: 10e9,
  live: true,
  ready: true,
  state: "ready",
  self_metrics: { core: true, ingest: true, runtime: false },
  health: "up",
  age_ns: 1e9,
  details: {
    ingestor: {
      receivers: [{ kind: "grpc", running: true, address: "[::]:4317", tls: true }],
      protocols: { otlp: { accepted: 42, failed: 1 } },
      destinations: [
        {
          name: "backend",
          health: "ok",
          primary: true,
          sent_requests: 40,
          failed_requests: 0,
          queue_depth: 0,
        },
      ],
      writer: {
        events: 42,
        segments: 3,
        bytes: 4096,
        failed_events: 0,
        retries: 0,
        backpressure: 0,
        pending_bytes: 0,
      },
    },
  },
};

const analyzer: Instance = {
  ...ingestor,
  instance_id: "ana-x",
  role: "analyzer",
  health: "stale",
  updated: new Date(Date.now() - 60000).toISOString(),
  details: {
    analyzer: {
      leases: [{ partition: 0, epoch: 2, expires: now }],
      findings_commits: 0,
      duplicate_window_resets: 0,
      replayed_segments: 0,
      findings_lost: 0,
      events: 40,
      duplicates: 1,
      bad_events: 0,
      segments: 3,
      errors: 0,
      leases_lost: 0,
      compacted_segments: 0,
      expired_segments: 0,
      lag_seconds: 2,
      captures: 3,
      definitions_revision: 4,
      definitions_error: "capture x: bad",
      recent_bad: [
        {
          event_id: "ev-9",
          ingestor_id: "ing-a",
          signal: "traces",
          protocol: "otlp_http",
          received: now,
          skipped: now,
          error: "decode: proto: bad wire type",
        },
      ],
    },
  },
};

function stub(): string[] {
  const urls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) => {
      urls.push(url);
      let body: unknown;
      if (url.includes("/cluster/instances")) {
        body = { total: 120, offset: 0, limit: 50, instances: [ingestor, analyzer], read: now };
      } else if (url.includes("/cluster/findings")) {
        body = { partitions: [{ partition: 0, state: "bad" }] };
      } else if (url.includes("/cluster/partitions")) {
        body = {
          read: now,
          partitions: [
            {
              partition: 0,
              holder: "ana-x",
              holder_boot: "b1",
              epoch: 2,
              leased: true,
              expires: now,
              pending_events: 5,
              streams: [
                {
                  ingestor_id: "ing-a",
                  boot_id: "b1",
                  checkpoint_seq: 7,
                  pending_segments: 2,
                  pending_events: 5,
                  pending_bytes: 2048,
                },
              ],
            },
            {
              partition: 1,
              leased: false,
              pending_events: 0,
              streams: [
                {
                  ingestor_id: "_kafka",
                  boot_id: "0123",
                  checkpoint_seq: 40,
                  pending_segments: 0,
                  pending_events: 1234,
                  pending_bytes: 0,
                },
              ],
            },
          ],
        };
      } else {
        body = {
          read: now,
          instances: { ingestor: { up: 1 }, analyzer: { stale: 1 } },
          partitions: 2,
          leased_partitions: 1,
          pending_events: 5,
          storage: { type: "file" },
          show_gone_ns: 3600e9,
          errors: ["registry: status/v1/x.json: bad"],
        };
      }
      return Promise.resolve(new Response(JSON.stringify(body)));
    }),
  );
  return urls;
}

describe("Cluster", () => {
  it("shows the summary, the instances, one detail and pages", async () => {
    const urls = stub();
    render(<Cluster live={false} tab="instances" />);
    expect(await screen.findByText("some without an analyzer")).toBeTruthy();
    expect(screen.getByText("1/2")).toBeTruthy();
    expect(screen.getByText("1 stale").className).toBe("sub text-warn");
    // The filter has the colors of the pills.
    expect(screen.getByRole("button", { name: "Stale" }).className).toBe("warn");
    expect(screen.getByRole("button", { name: "Offline" }).className).toBe("bad");
    expect(screen.getByText("registry: status/v1/x.json: bad")).toBeTruthy();
    fireEvent.click(await screen.findByText("ing-a"));
    expect(await screen.findByText(/42 accepted · 1 failed/)).toBeTruthy();
    // The receivers and the destinations are on the Pipeline page.
    expect(screen.queryByText(/backend/)).toBeNull();
    fireEvent.click(screen.getByText("Receivers and destinations of this ingestor"));
    expect(pipelineIngestor()).toBe("ing-a");
    fireEvent.click(screen.getByText("ana-x"));
    expect(await screen.findByText(/this state can be old/)).toBeTruthy();
    expect(screen.getByText("partition 0")).toBeTruthy();
    expect(screen.getByText("3 · catalog revision 4")).toBeTruthy();
    expect(screen.getByText("Capture catalog: capture x: bad")).toBeTruthy();
    expect(screen.getByText(/from ing-a · ev-9: decode: proto: bad wire type/)).toBeTruthy();
    expect(screen.getByText("1–50 of 120")).toBeTruthy();
    fireEvent.click(screen.getByText("Next"));
    await vi.waitFor(() => {
      expect(urls.some((u) => u.includes("offset=50"))).toBe(true);
    });
    fireEvent.click(screen.getByRole("button", { name: "Analyzers" }));
    await vi.waitFor(() => {
      expect(urls.some((u) => u.includes("role=analyzer") && u.includes("offset=0"))).toBe(true);
    });
  });

  it("shows the partitions with their holder and the stream backlog", async () => {
    stub();
    render(<Cluster live={false} tab="partitions" />);
    expect(await screen.findByText("leased")).toBeTruthy();
    expect(screen.getByText("free")).toBeTruthy();
    expect(screen.getByText(/cp 7 · 2 segments/)).toBeTruthy();
    expect(screen.getByText(/Kafka topic/)).toBeTruthy();
    expect(screen.getByText(/cp 40 · 1,234 records/)).toBeTruthy();
  });

  it("opens the tab of the link", async () => {
    stub();
    const { rerender } = render(<Cluster live={false} tab="instances" />);
    expect(await screen.findByRole("switch", { name: "Current boots only" })).toBeTruthy();
    rerender(<Cluster live={false} tab="partitions" />);
    expect(await screen.findByText("leased")).toBeTruthy();
  });
});

describe("Cluster tabs", () => {
  it("starts with the health of the ingestors and the analyzers", async () => {
    stub();
    render(<Cluster live={false} />);
    expect(await screen.findByRole("heading", { name: "Ingestors" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Health" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Settings" }).getAttribute("href")).toBe(
      "#/cluster?tab=settings",
    );
  });

  it("has the state of the findings snapshots", async () => {
    setMain(true);
    stub();
    render(<Cluster live={false} tab="partitions" />);
    expect(await screen.findByText("Findings of the analyzers")).toBeTruthy();
    expect(await screen.findByText(/Partition 0 is bad/)).toBeTruthy();
    setMain(false);
  });
});

describe("cluster helpers", () => {
  it("maps health, notes and queries", () => {
    expect(healthState("up")).toBe("ok");
    expect(healthState("stale")).toBe("warn");
    expect(healthState("offline")).toBe("error");
    expect(stateNote(ingestor)).toBeNull();
    expect(stateNote({ ...ingestor, health: "offline", state: "stopped" })).toBe(
      "The process stopped.",
    );
    expect(stateNote({ ...ingestor, health: "offline" })).toMatch(/No heartbeat since/);
    expect(instancesQuery("", "", false, 0)).toBe("/cluster/instances?offset=0&limit=50");
    expect(instancesQuery("ingestor", "up", true, 50)).toBe(
      "/cluster/instances?offset=50&limit=50&role=ingestor&health=up&current=true",
    );
  });
});

describe("InstanceDetail", () => {
  it("shows the capture catalog of Main", () => {
    const main: Instance = {
      ...ingestor,
      role: "main",
      details: { main: { captures: 2, definitions_revision: 7 } },
    };
    render(<InstanceDetail i={main} onClose={vi.fn()} />);
    expect(screen.getByText("Capture catalog")).toBeTruthy();
    expect(screen.getByText("7")).toBeTruthy();
  });
});
