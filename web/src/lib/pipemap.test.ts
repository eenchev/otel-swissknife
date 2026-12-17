import { buildGraph, flowKey, type MapFlow, type MapReport, rates, senderOf, serviceOf } from "./pipemap";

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
  first_seen: "",
  last_seen: "",
  active: true,
};

const rep: MapReport = {
  overflow: 0,
  flows: [
    flow,
    { ...flow, service: "cart", namespace: "", sdk: "", items: 4, active: false },
    { ...flow, signal: "logs", service: "", agent: "", peer: "", transport: "http/protobuf", items: 1 },
  ],
  destinations: [
    { name: "tempo", protocol: "grpc", signals: ["traces"], disabled: false, health: "ok", sent_items: 14, failed_items: 0, dropped_requests: 0 },
    { name: "off", protocol: "grpc", signals: ["traces", "logs"], disabled: true, health: "disabled", sent_items: 0, failed_items: 0, dropped_requests: 0 },
  ],
};

describe("pipemap", () => {
  it("names services and senders", () => {
    expect(serviceOf(flow)).toBe("shop/checkout");
    expect(serviceOf({ ...flow, namespace: "", service: "" })).toBe("(no service.name)");
    expect(senderOf(flow)).toBe("otelcol/0.110.0 @ 10.0.0.5");
    expect(senderOf({ ...flow, agent: "", peer: "" })).toBe("unknown agent");
  });

  it("builds the columns and edges", () => {
    const g = buildGraph(rep);
    expect(g.columns.map((c) => c.length)).toEqual([3, 2, 2, 2]);
    expect(g.columns[0]?.[0]?.label).toBe("shop/checkout");
    expect(g.columns[1]?.[0]).toMatchObject({ label: "otelcol/0.110.0 @ 10.0.0.5", items: 14, active: true });
    const toTempo = g.edges.filter((e) => e.to === "d:tempo");
    expect(toTempo).toEqual([{ from: "r:grpc", to: "d:tempo", items: 14, active: true }]);
    expect(g.edges.some((e) => e.to === "d:off")).toBe(false);
    expect(g.columns[3]?.[1]).toMatchObject({ active: false, health: "disabled" });
  });

  it("computes rates", () => {
    expect(rates(null, rep, 3).size).toBe(0);
    const later = { ...rep, flows: [{ ...flow, items: 40 }] };
    expect(rates(rep, later, 3).get(flowKey(flow))).toBe(10);
  });
});
