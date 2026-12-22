// The Cluster page stays fast with a large setup: one page of 500 boots
// (the largest API page) and 1024 partitions.
import { render, screen } from "@testing-library/preact";
import { describe, expect, it, vi } from "vitest";

import type { Instance } from "../lib/clusterTypes";
import { Cluster } from "./cluster";

const now = new Date().toISOString();

function boot(i: number): Instance {
  return {
    version: 1,
    tenant_id: "default",
    instance_id: `an-${String(i)}`,
    role: "analyzer",
    boot_id: `20261221T100000Z-${String(i)}`,
    app_version: "dev",
    age_ns: 0,
    started: now,
    updated: now,
    interval_ns: 10e9,
    live: true,
    ready: true,
    state: "ready",
    health: "up",
  };
}

const partitions = Array.from({ length: 1024 }, (_, p) => ({
  partition: p,
  holder: `an-${String(p % 500)}`,
  holder_boot: "b",
  epoch: 1,
  leased: true,
  expires: now,
  pending_events: p,
  streams: [
    {
      ingestor_id: "ing-0",
      boot_id: "b",
      checkpoint_seq: p,
      pending_segments: 1,
      pending_events: p,
      pending_bytes: 1024,
    },
  ],
}));

describe("Cluster page with a large setup", () => {
  it("renders 500 boots and 1024 partitions in time", async () => {
    const instances = Array.from({ length: 500 }, (_, i) => boot(i));
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) => {
        const body = url.includes("/cluster/instances")
          ? { total: 5000, offset: 0, limit: 500, instances, read: now }
          : url.includes("/cluster/partitions")
            ? { read: now, partitions }
            : {
                read: now,
                instances: { analyzer: { up: 500 } },
                partitions: 1024,
                leased_partitions: 1024,
                pending_events: 0,
              };
        return Promise.resolve(new Response(JSON.stringify(body)));
      }),
    );
    let t0 = performance.now();
    const { rerender } = render(<Cluster live={false} tab="instances" />);
    expect(await screen.findByText("an-499")).toBeTruthy();
    const list = performance.now() - t0;
    t0 = performance.now();
    rerender(<Cluster live={false} tab="partitions" />);
    expect(await screen.findByText("1023")).toBeTruthy();
    const parts = performance.now() - t0;
    // jsdom is slower than a browser: these bounds catch a regression to
    // quadratic work, not small changes.
    expect(list).toBeLessThan(3000);
    expect(parts).toBeLessThan(3000);
  });
});
