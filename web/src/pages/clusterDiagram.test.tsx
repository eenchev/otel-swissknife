import { fireEvent, render, screen } from "@testing-library/preact";

import { groupNodes, mainRoles, shorten } from "../lib/clusterNodes";
import type { ClusterSummary, Instance, MainDetails } from "../lib/clusterTypes";
import { ClusterDiagram } from "./clusterDiagram";

const now = new Date().toISOString();

function inst(id: string, role: string, more: Partial<Instance> = {}): Instance {
  return {
    version: 1,
    tenant_id: "default",
    instance_id: id,
    role,
    boot_id: "b",
    app_version: "0.3.0",
    started: now,
    updated: now,
    interval_ns: 10e9,
    live: true,
    ready: true,
    state: "ready",
    health: "up",
    age_ns: 0,
    ...more,
  };
}

const main = (id: string, d: Partial<MainDetails>): Instance =>
  inst(id, "main", { details: { main: { definitions_revision: 1, captures: 0, ...d } } });

const sum: ClusterSummary = {
  read: now,
  instances: {},
  partitions: 8,
  leased_partitions: 6,
  pending_events: 12,
};

function show(list: Instance[], onSelect = vi.fn()): ReturnType<typeof vi.fn> {
  const rates = new Map([["ing-0/b", 25]]);
  render(
    <ClusterDiagram sum={sum} list={list} rates={rates} selected={undefined} onSelect={onSelect} />,
  );
  return onSelect;
}

describe("ClusterDiagram", () => {
  it("draws the processes and the shared storage, and opens a process", () => {
    const onSelect = show([
      inst("main-0", "main"),
      inst("ing-0", "ingestor"),
      inst("ana-0", "analyzer", { health: "stale" }),
    ]);
    expect(screen.getByText("version 0.3.0")).toBeTruthy();
    expect(screen.getByText("25 events/s")).toBeTruthy();
    expect(screen.getByText("6/8 partitions leased").getAttribute("fill")).toBe("var(--bad)");
    expect(screen.getByText(/^stale · /).getAttribute("fill")).toBe("var(--warn)");
    fireEvent.click(screen.getByText("ing-0"));
    expect(onSelect).toHaveBeenCalledWith("ing-0/b");
  });

  it("opens the partitions from the storage, also with the keyboard", () => {
    show([inst("main-0", "main")]);
    fireEvent.keyDown(screen.getByRole("button", { name: /Shared storage/ }), { key: "Enter" });
    expect(location.hash).toBe("#/cluster?tab=partitions");
    expect(screen.getByText("No ingestor is running")).toBeTruthy();
    expect(screen.getByText("No analyzer is running")).toBeTruthy();
  });

  it("tells the leader from the standbys and a leader that crashed", () => {
    const old = main("main-0", { leader_epoch: 3 });
    const wait = main("main-1", { standby: true });
    const lead = main("main-2", { leader_epoch: 4 });
    expect([...mainRoles([old, wait, lead]).values()]).toEqual([
      "former leader",
      "standby",
      "leader",
    ]);
    expect(mainRoles([main("main-0", {})]).size).toBe(0);
    const nodes = groupNodes([old, wait, lead], "main", new Map());
    expect(nodes.map((n) => n.title)).toEqual(["main-2", "main-0", "main-1"]);
  });

  it("draws a process that went away, but not one that stopped", () => {
    const nodes = groupNodes(
      [
        inst("a", "ingestor", { health: "offline", state: "stopped" }),
        inst("b", "ingestor", { health: "offline" }),
      ],
      "ingestor",
      new Map(),
    );
    expect(nodes.map((n) => [n.title, n.tone])).toEqual([["b", "bad"]]);
  });

  it("draws the processes with a problem first when there are too many", () => {
    const many = Array.from({ length: 30 }, (_, i) =>
      inst(`ing-${String(i)}`, "ingestor", { health: i === 29 ? "stale" : "up" }),
    );
    const nodes = groupNodes(many, "ingestor", new Map());
    expect(nodes[0]?.title).toBe("ing-29");
    expect(nodes.at(-1)?.title).toBe("20 more");
  });

  it("cuts a long name in the middle", () => {
    expect(shorten("otel-swissknife-ingestor-0", 13)).toBe("otel-s…stor-0");
    expect(shorten("main", 13)).toBe("main");
  });
});
