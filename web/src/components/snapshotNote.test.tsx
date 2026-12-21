import { render, screen } from "@testing-library/preact";
import { describe, expect, it } from "vitest";

import { type FindingPartition, SnapshotSummary } from "./snapshotNote";

const now = Date.parse("2026-12-21T22:00:00Z");

function part(p: number, state: string, committed?: string): FindingPartition {
  return {
    partition: p,
    state,
    committed,
    analyzer: { id: "an-1", boot_id: "b1" },
    epoch: 1,
    positions: [],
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

  it("says when nothing is committed yet", () => {
    render(<SnapshotSummary now={now} parts={[part(0, "empty")]} />);
    expect(screen.getByText(/No committed findings yet/)).toBeTruthy();
  });
});
