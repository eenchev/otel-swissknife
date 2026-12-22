import { render, screen } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setMain } from "../lib/features";
import { type FindingPartition, SnapshotNote, SnapshotSummary } from "./snapshotNote";

const now = Date.parse("2026-12-21T22:00:00Z");

function part(p: number, state: string, committed?: string): FindingPartition {
  return {
    partition: p,
    state,
    committed,
    analyzer: { id: "an-1", boot_id: "b1" },
    epoch: 1,
    positions: [],
    position_count: 0,
    duplicate_window_resets: 1,
  };
}

describe("SnapshotSummary", () => {
  it("tells the age of the oldest snapshot and each partition with a problem", () => {
    render(
      <SnapshotSummary
        now={now}
        parts={[
          part(0, "ok", "2026-12-21T21:59:30Z"),
          part(1, "stale", "2026-12-21T21:50:00Z"),
          part(2, "missing", "2026-12-21T21:58:00Z"),
          part(3, "empty"),
        ]}
      />,
    );
    expect(screen.getByText(/2 of 4 partitions; the oldest is from 10m ago/)).toBeTruthy();
    expect(screen.getByText(/Partition 1 is stale/).textContent).toContain("last commit 10m ago");
    expect(screen.getByText(/Partition 2 is missing/)).toBeTruthy();
    expect(screen.queryByText(/Partition 3/)).toBeNull();
  });

  it("tells a recent loss of findings, also when the partition is ok again", () => {
    const lost = (time: string): FindingPartition["lost"] => ({
      time,
      snapshot: "s",
      reason: "the snapshot is gone",
      count: 1,
    });
    render(
      <SnapshotSummary
        now={now}
        parts={[
          { ...part(0, "ok", "2026-12-21T21:59:30Z"), lost: lost("2026-12-21T21:00:00Z") },
          { ...part(1, "ok", "2026-12-21T21:59:30Z"), lost: lost("2026-12-19T21:00:00Z") },
        ]}
      />,
    );
    expect(screen.getByText(/Partition 0 lost its findings/).textContent).toContain(
      "the snapshot is gone",
    );
    expect(screen.queryByText(/Partition 1/)).toBeNull();
  });

  it("says when nothing is committed yet", () => {
    render(<SnapshotSummary now={now} parts={[part(0, "empty")]} />);
    expect(screen.getByText(/No committed findings yet/)).toBeTruthy();
  });
});

describe("SnapshotNote", () => {
  afterEach(() => {
    setMain(false);
    vi.unstubAllGlobals();
  });

  it("reads the committed findings of Main", async () => {
    const get = vi.fn((_url: string) =>
      Promise.resolve(new Response(JSON.stringify({ partitions: [part(3, "empty")] }))),
    );
    vi.stubGlobal("fetch", get);
    setMain(true);
    const { container } = render(<SnapshotNote />);
    await vi.waitFor(() => {
      expect(container.querySelector(".hint")).not.toBeNull();
    });
    expect(get.mock.calls[0]?.[0]).toBe("/api/v1/cluster/findings");
  });
});
