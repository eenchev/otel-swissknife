import { render, screen } from "@testing-library/preact";

import { duration } from "../lib/format";
import { clusterNeedsLook, processNeedsLook, type ProcessHealth } from "../lib/selfHealth";
import { Health, StorageCard } from "./health";

const h: ProcessHealth = {
  ready: true,
  role: "standalone",
  version: "0.2.0",
  revision: "36b047d9eb92ee4f46e6d8286fa36c71a2c4e93f",
  started: new Date(Date.now() - 3_700_000).toISOString(),
  goroutines: 40,
  heap_bytes: 1024,
  resident_bytes: 4096,
  inspection: { dropped: 7, queue_depth: 1, queue_capacity: 8192 },
};

describe("Health", () => {
  it("shows the process and its storage", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          Response.json(
            url.includes("/storage")
              ? { type: "memory", encrypted: false, writer: {}, captures: [], raw: {} }
              : h,
          ),
        ),
      ),
    );
    render(<Health live={false} tab={null} />);
    expect(await screen.findByText("Ready")).toBeTruthy();
    expect(screen.getByText("1 h 1 min")).toBeTruthy();
    expect(screen.getByText("4.0 KiB")).toBeTruthy();
    expect(screen.getByText("36b047d9").title).toBe(h.revision);
    expect(screen.getByText(/7 requests were forwarded but not inspected/)).toBeTruthy();
    expect(await screen.findByText(/a restart clears the captures/)).toBeTruthy();
    vi.unstubAllGlobals();
  });

  it("sums the store and shows its errors", () => {
    const cap = { id: "a", items: 3, bytes: 1024, partitions: [] };
    render(
      <StorageCard
        s={{
          type: "file",
          encrypted: true,
          writer: { tenant_id: "default" },
          captures: [cap, { ...cap, id: "b", error: "bad segment" }],
          raw: { max_age: "0s", max_size: 0 },
          history: { levels: [], writes: 5, failed: 2, error: "disk full" },
        }}
      />,
    );
    expect(screen.getByText("file · encrypted")).toBeTruthy();
    expect(screen.getByText("6 in 2 captures · 2.0 KiB")).toBeTruthy();
    expect(screen.getByText("b: bad segment")).toBeTruthy();
    expect(screen.getByText("disk full")).toBeTruthy();
    expect(screen.getByText("2 failed").className).toBe("text-bad");
  });
});

describe("needs a look", () => {
  const s = {
    read: "",
    instances: { ingestor: { up: 2 } },
    partitions: 4,
    leased_partitions: 4,
    pending_events: 9,
    storage: { type: "file" },
    show_gone_ns: 3600e9,
  };
  it("is on for a problem of the process or the cluster only", () => {
    expect(processNeedsLook(null)).toBe(false);
    expect(processNeedsLook({ ...h, inspection: { ...h.inspection, dropped: 0 } })).toBe(false);
    expect(processNeedsLook(h)).toBe(true);
    expect(clusterNeedsLook(null, null)).toBe(false);
    expect(clusterNeedsLook(s, null)).toBe(false);
    expect(clusterNeedsLook({ ...s, instances: { main: { up: 1, stale: 1 } } }, null)).toBe(true);
    expect(clusterNeedsLook({ ...s, leased_partitions: 3 }, null)).toBe(true);
    expect(clusterNeedsLook({ ...s, warnings: ["no analyzer"] }, null)).toBe(true);
  });
});

describe("duration", () => {
  it("shows the two largest units", () => {
    const at = (s: number): string => duration(new Date(0).toISOString(), s * 1000);
    expect([at(0), at(59), at(3600), at(97_200)]).toEqual(["0 s", "59 s", "1 h", "1 d 3 h"]);
  });
});
