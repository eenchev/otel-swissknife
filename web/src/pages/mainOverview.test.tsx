import { render, screen } from "@testing-library/preact";

import type { Instance } from "../lib/clusterTypes";
import { roleSub } from "./clusterTiles";
import { MainOverview, rateOf } from "./mainOverview";
import { ingestorDests } from "./composer";

const now = new Date().toISOString();

function inst(id: string, role: string, details: Instance["details"]): Instance {
  return {
    version: 1,
    tenant_id: "default",
    instance_id: id,
    role,
    boot_id: "b-" + id,
    app_version: "dev",
    started: now,
    updated: now,
    interval_ns: 10e9,
    live: true,
    ready: true,
    state: "ready",
    health: "up",
    age_ns: 0,
    details,
  };
}

const writer = { segments: 1, bytes: 1, retries: 0, backpressure: 0, pending_bytes: 2048 };
const list = [
  inst("ing-a", "ingestor", {
    ingestor: {
      receivers: [],
      protocols: {},
      destinations: [
        {
          name: "backend",
          health: "failing",
          sent_requests: 1,
          failed_requests: 9,
          queue_depth: 0,
        },
      ],
      writer: { ...writer, events: 10, failed_events: 3 },
    },
  }),
  inst("ana-a", "analyzer", {
    analyzer: {
      leases: [{ partition: 0, epoch: 1, expires: now }],
      findings_commits: 0,
      duplicate_window_resets: 0,
      replayed_segments: 0,
      findings_lost: 0,
      events: 9,
      duplicates: 0,
      bad_events: 2,
      segments: 1,
      errors: 0,
      leases_lost: 0,
      compacted_segments: 0,
      expired_segments: 0,
      lag_seconds: 4,
      captures: 1,
      definitions_revision: 1,
    },
  }),
];

function stub(): void {
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) => {
      const body = url.includes("/cluster/instances")
        ? { total: 2, offset: 0, limit: 500, instances: list, read: now }
        : url.includes("/map")
          ? { flows: [], overflow: 0, destinations: [] }
          : {
              read: now,
              instances: { main: { up: 1 }, ingestor: { up: 1 }, analyzer: { up: 1, offline: 1 } },
              partitions: 4,
              leased_partitions: 4,
              pending_events: 7,
            };
      return Promise.resolve(new Response(JSON.stringify(body)));
    }),
  );
}

describe("MainOverview", () => {
  it("shows the processes, the ingestors, the analyzers and no live tail", async () => {
    stub();
    render(
      <MainOverview
        live={false}
        captures={[]}
        signals={<i>signals</i>}
        pipeline={<i>pipeline</i>}
      />,
    );
    expect(await screen.findByText("1 offline")).toBeTruthy();
    expect(screen.getByText("all leased")).toBeTruthy();
    expect(await screen.findByText("ing-a")).toBeTruthy();
    expect(screen.getByText("backend: failing")).toBeTruthy();
    expect(screen.getByText("ana-a")).toBeTruthy();
    expect(screen.getByText("4 s")).toBeTruthy();
    expect(screen.getByText(/No capture filter yet/)).toBeTruthy();
  });

  it("works out the rate from two heartbeats", () => {
    expect(rateOf(undefined, { t: 1000, n: 5 })).toBeNull();
    expect(rateOf({ t: 1000, n: 5 }, { t: 1000, n: 9 })).toBeNull();
    expect(rateOf({ t: 1000, n: 5 }, { t: 3000, n: 1 })).toBeNull();
    expect(rateOf({ t: 1000, n: 5 }, { t: 3000, n: 25 })).toBe(10);
  });

  it("tells the processes that are not up", () => {
    expect(roleSub({})).toBe("none");
    expect(roleSub({ up: 2 })).toBe("all up");
    expect(roleSub({ up: 1, stale: 1, offline: 2 })).toBe("1 stale · 2 offline");
  });
});

describe("ingestorDests", () => {
  it("lists the destinations of the running ingestors once", () => {
    const down = list.map((i) => ({ ...i, instance_id: "z" + i.instance_id, health: "offline" }));
    const d = ingestorDests([...list, ...list, ...down]);
    expect(d.map((x) => x.config.name)).toEqual(["backend"]);
  });
});
