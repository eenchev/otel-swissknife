import { fireEvent, render, screen } from "@testing-library/preact";

import { groupNodes, mainRoles, shorten } from "../lib/clusterNodes";
import type { ClusterSummary, Instance, MainDetails } from "../lib/clusterTypes";
import { ClusterDiagram, storageNames } from "./clusterDiagram";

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
  show_gone_ns: 3600e9,
  storage: {
    type: "s3",
    bucket: "osk",
    prefix: "prod/",
    region: "eu-west-1",
    endpoint: "minio:9000",
  },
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
    expect(screen.getByText("S3 · osk/prod")).toBeTruthy();
    expect(screen.getByText("eu-west-1 · minio:9000")).toBeTruthy();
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
    const nodes = groupNodes([old, wait, lead], "main", new Map(), 3600e9);
    expect(nodes.map((n) => n.title)).toEqual(["main-2", "main-0", "main-1"]);
  });

  it("says that a group has only gone processes, and a stopped Main does not lead", () => {
    const old = main("main-0", { leader_epoch: 3 });
    const nodes = groupNodes(
      [{ ...old, health: "offline", state: "stopped" }, main("main-1", { standby: true })],
      "main",
      new Map(),
      3600e9,
    );
    expect(nodes.map((n) => n.stat)).toEqual(["standby", "former leader"]);
    const gone = inst("a", "analyzer", { health: "offline" });
    expect(groupNodes([gone], "analyzer", new Map(), 3600e9).map((n) => n.kind)).toEqual([
      "none",
      "instance",
    ]);
  });

  it("draws the gone processes last, for a limited time", () => {
    const nodes = groupNodes(
      [
        inst("stopped", "ingestor", { health: "offline", state: "stopped", age_ns: 60e9 }),
        inst("crashed", "ingestor", { health: "offline", age_ns: 60e9 }),
        inst("long-gone", "ingestor", { health: "offline", age_ns: 7200e9 }),
        inst("up", "ingestor"),
      ],
      "ingestor",
      new Map(),
      3600e9,
    );
    expect(nodes.map((n) => [n.title, n.tone])).toEqual([
      ["up", "ok"],
      ["crashed", "bad"],
      ["stopped", "gone"],
    ]);
    expect(nodes[2]?.status).toMatch(/^stopped · /);
  });

  it("draws the processes with a problem first when there are too many", () => {
    const many = Array.from({ length: 30 }, (_, i) =>
      inst(`ing-${String(i)}`, "ingestor", { health: i === 29 ? "stale" : "up" }),
    );
    const nodes = groupNodes(many, "ingestor", new Map(), 3600e9);
    expect(nodes[0]?.title).toBe("ing-29");
    expect(nodes.at(-1)?.title).toBe("20 more");
  });

  it("names the topic of a Kafka log", () => {
    render(
      <ClusterDiagram
        sum={{ ...sum, kafka_topic: "events" }}
        list={[]}
        rates={new Map()}
        selected={undefined}
        onSelect={vi.fn()}
      />,
    );
    expect(screen.getByText("Kafka log, shared storage")).toBeTruthy();
    expect(screen.getByText("Kafka · events")).toBeTruthy();
  });

  it("names a storage without a prefix, and a folder", () => {
    expect(storageNames({ type: "s3", bucket: "osk", endpoint: "s3.amazonaws.com" })).toEqual([
      "S3 · osk",
      "s3.amazonaws.com",
    ]);
    expect(storageNames({ type: "file", dir: "/data" })).toEqual(["File · /data"]);
  });

  it("cuts a long name in the middle", () => {
    expect(shorten("otel-swissknife-ingestor-0", 13)).toBe("otel-s…stor-0");
    expect(shorten("main", 13)).toBe("main");
  });
});
