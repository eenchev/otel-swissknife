import {
  columnValues,
  buildGraph,
  filterFlows,
  filterReport,
  matches,
  type MapFlow,
  type MapReport,
  senderOf,
  serviceOf,
} from "./pipemap";

const flow: MapFlow = {
  signal: "traces",
  service: "checkout",
  namespace: "shop",
  sdk: "go",
  agent: "otelcol/0.110.0",
  peer: "10.0.0.5",
  transport: "grpc",
  items: 10,
  requests: 2,
  rate: 0.5,
  first_seen: "",
  last_seen: "",
  active: true,
};

const rep: MapReport = {
  overflow: 0,
  pipelines: [],
  flows: [
    flow,
    { ...flow, service: "cart", namespace: "", sdk: "", items: 4, active: false },
    {
      ...flow,
      signal: "logs",
      service: "",
      agent: undefined,
      peer: "",
      transport: "http/protobuf",
      items: 1,
    },
  ],
  destinations: [
    {
      name: "tempo",
      protocol: "grpc",
      signals: ["traces"],
      disabled: false,
      health: "ok",
      sent_items: 14,
      failed_items: 0,
      dropped_requests: 0,
    },
    {
      name: "off",
      protocol: "grpc",
      signals: ["traces", "logs"],
      disabled: true,
      health: "disabled",
      sent_items: 0,
      failed_items: 0,
      dropped_requests: 0,
    },
  ],
};

describe("pipemap", () => {
  it("names services and senders", () => {
    expect(serviceOf(flow)).toBe("shop/checkout");
    expect(serviceOf({ ...flow, namespace: "", service: "" })).toBe("(no service)");
    expect(senderOf(flow)).toBe("otelcol/0.110.0 @ 10.0.0.5");
    expect(senderOf({ ...flow, agent: undefined, peer: "" })).toBe("unknown sender");
    expect(senderOf({ ...flow, agent: undefined })).toBe("10.0.0.5");
    expect(senderOf({ ...flow, agent: undefined, peer: "loadgen" })).toBe(
      "synthetic data (load generator)",
    );
  });

  it("filters the flows by a column", () => {
    const flows = [flow, { ...flow, transport: "http", service: "cart", namespace: "" }];
    expect(columnValues(flows, "receiver")).toEqual(["grpc", "http"]);
    expect(filterFlows(flows, "service", "cart")).toHaveLength(1);
    expect(filterFlows(flows, "service", "")).toHaveLength(2);
    expect(filterFlows(flows, "", "cart")).toHaveLength(2);
    expect(columnValues(flows, "")).toEqual([]);
  });

  it("builds the columns and edges", () => {
    const g = buildGraph(rep);
    expect([g.services, g.senders, g.receivers, g.destinations].map((c) => c.length)).toEqual([
      3, 2, 2, 2,
    ]);
    expect(g.services[0]?.label).toBe("shop/checkout");
    expect(g.senders[0]).toMatchObject({
      label: "otelcol/0.110.0 @ 10.0.0.5",
      items: 14,
      active: true,
    });
    const toTempo = g.direct.filter((e) => e.to === "d:tempo");
    expect(toTempo).toEqual([{ from: "r:grpc", to: "d:tempo", items: 14, rate: 1, active: true }]);
    expect(g.direct.some((e) => e.to === "d:off")).toBe(false);
    expect(g.destinations[1]).toMatchObject({ active: false, health: "disabled", rate: 0 });
  });

  it("draws no line to the destinations for a flow that the proxy does not send", () => {
    const own: MapFlow = { ...flow, service: "otel-swissknife", transport: "http/protobuf" };
    const r: MapReport = { ...rep, flows: [flow, { ...own, not_forwarded: true }] };
    const g = buildGraph(r);
    expect(g.direct.filter((e) => e.to === "d:tempo").map((e) => e.from)).toEqual(["r:grpc"]);
    expect(g.destinations[0]?.rate).toBe(flow.rate);
    expect(g.receivers).toHaveLength(2); // it still shows how far the flow goes
    expect(matches({ ...own, not_forwarded: true }, "d:tempo", r)).toBe(false);
  });

  const piped: MapReport = {
    ...rep,
    pipelines: [
      {
        signal: "traces",
        steps: [
          { type: "filter", name: "drop", kept_items: 7, dropped_items: 7 },
          { type: "tail_sampling", kept_items: 7, dropped_items: 0, waiting_traces: 2 },
        ],
      },
      { signal: "metrics", steps: [] },
      { signal: "logs", steps: [] },
    ],
    destinations: rep.destinations.map((d) => ({
      ...d,
      failed_items: d.name === "tempo" ? 3 : 0,
      steps: ["fault_injection"],
    })),
  };

  it("puts the pipelines between the receivers and the destinations", () => {
    const g = buildGraph(piped);
    // Metrics has no flows, so it has no box.
    expect(g.pipelines.map((n) => [n.label, n.items, n.hint])).toEqual([
      ["Traces", 14, ""],
      ["Logs", 1, "no steps"],
    ]);
    expect(g.pipelines[0]?.rows).toEqual([
      { kind: "filter", name: "drop", value: "−7", title: "7 items kept, 7 dropped" },
      {
        kind: "tail sampling",
        name: "",
        value: "2 waiting",
        title: "7 items kept, 0 dropped, 2 waiting traces",
      },
    ]);
    // The lines after the pipeline have what its steps let through.
    expect(g.piped.map((e) => [e.from, e.to, e.items])).toEqual([
      ["r:grpc", "x:traces", 14],
      ["r:http/protobuf", "x:logs", 1],
      ["x:traces", "d:tempo", 7],
    ]);
    expect(g.destinations[0]?.rate).toBe(0.5);
    expect(g.destinations[0]?.rows?.map((r) => [r.kind, r.value])).toEqual([
      ["fault injection", ""],
      ["failed", "−3"],
    ]);
  });

  it("hides the counts of the steps while the flows are filtered", () => {
    expect(filterReport(piped, "", "")).toBe(piped);
    const r = filterReport(piped, "service", "cart");
    expect(r.flows).toHaveLength(1);
    expect(buildGraph(r).pipelines[0]?.rows?.map((x) => x.value)).toEqual(["", ""]);
  });

  it("matches the flows of a box", () => {
    expect(matches(flow, "s:shop/checkout", rep)).toBe(true);
    expect(matches(flow, "s:cart", rep)).toBe(false);
    expect(matches(flow, "p:otelcol/0.110.0 @ 10.0.0.5", rep)).toBe(true);
    expect(matches(flow, "r:grpc", rep)).toBe(true);
    expect(matches(flow, "d:tempo", rep)).toBe(true);
    expect(matches(flow, "d:off", rep)).toBe(false);
    expect(matches(flow, "d:none", rep)).toBe(false);
    expect(matches(flow, "x:traces", rep)).toBe(true);
    expect(matches(flow, "x:logs", rep)).toBe(false);
  });
});
