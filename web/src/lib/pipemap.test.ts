import {
  columnValues,
  filterFlows,
  buildGraph,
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
    expect(g.columns.map((c) => c.length)).toEqual([3, 2, 2, 2]);
    expect(g.columns[0]?.[0]?.label).toBe("shop/checkout");
    expect(g.columns[1]?.[0]).toMatchObject({
      label: "otelcol/0.110.0 @ 10.0.0.5",
      items: 14,
      active: true,
    });
    const toTempo = g.edges.filter((e) => e.to === "d:tempo");
    expect(toTempo).toEqual([{ from: "r:grpc", to: "d:tempo", items: 14, rate: 1, active: true }]);
    expect(g.edges.some((e) => e.to === "d:off")).toBe(false);
    expect(g.columns[3]?.[1]).toMatchObject({ active: false, health: "disabled", rate: 0 });
  });

  it("draws no line to the destinations for a flow that the proxy does not send", () => {
    const own: MapFlow = { ...flow, service: "otel-swissknife", transport: "http/protobuf" };
    const r: MapReport = { ...rep, flows: [flow, { ...own, not_forwarded: true }] };
    const g = buildGraph(r);
    expect(g.edges.filter((e) => e.to === "d:tempo").map((e) => e.from)).toEqual(["r:grpc"]);
    expect(g.columns[3]?.[0]?.rate).toBe(flow.rate);
    expect(g.columns[2]).toHaveLength(2); // it still shows how far the flow goes
    expect(matches({ ...own, not_forwarded: true }, "d:tempo", r)).toBe(false);
  });

  it("matches the flows of a box", () => {
    expect(matches(flow, "s:shop/checkout", rep)).toBe(true);
    expect(matches(flow, "s:cart", rep)).toBe(false);
    expect(matches(flow, "p:otelcol/0.110.0 @ 10.0.0.5", rep)).toBe(true);
    expect(matches(flow, "r:grpc", rep)).toBe(true);
    expect(matches(flow, "d:tempo", rep)).toBe(true);
    expect(matches(flow, "d:off", rep)).toBe(false);
    expect(matches(flow, "d:none", rep)).toBe(false);
  });
});
