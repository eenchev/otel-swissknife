import type { DestConfig } from "../lib/types";
import { cleanRetry, toBody, shortTimes } from "./destForm";
import type { LBForm } from "./otlpFields";

const base: DestConfig = {
  name: "main",
  endpoint: "collector:4317",
  protocol: "grpc",
  signals: ["traces"],
  primary: true,
  tls: { insecure: true },
  headers: {},
  forward_headers: "authorization, x-tenant",
  compression: "none",
  timeout: "10s",
  queue: { size: 1000, workers: 4 },
  retry: { enabled: null },
};
const noLB: LBForm = {
  on: false,
  routing: "trace_id",
  dns: "",
  dnsInterval: "",
  endpointsText: "",
};

describe("toBody", () => {
  it("sends no endpoint or headers for a black hole", () => {
    expect(toBody({ ...base, type: "blackhole" }, noLB, "x: y", null)).toEqual({
      name: "main",
      type: "blackhole",
      signals: ["traces"],
      primary: true,
      timeout: "10s",
      queue: { size: 1000, workers: 4 },
      retry: { enabled: null },
    });
  });

  it("keeps a disabled destination disabled", () => {
    for (const type of ["", "blackhole", "kafka"]) {
      const kafka = { brokers: ["k:9092"], topics: {}, encoding: "otlp_proto" };
      const b = toBody({ ...base, type, kafka, enabled: false }, noLB, "", null) as DestConfig;
      expect(b.enabled).toBe(false);
    }
  });

  it("builds a Kafka destination without empty topics", () => {
    const kafka = {
      brokers: ["k:9092", ""],
      topics: { traces: "spans", logs: "" },
      encoding: "otlp_json",
    };
    const b = toBody({ ...base, type: "kafka", kafka }, noLB, "x: y", null) as DestConfig;
    expect(b.kafka).toEqual({
      brokers: ["k:9092"],
      topics: { traces: "spans" },
      encoding: "otlp_json",
    });
    expect(b.forward_headers).toEqual(["authorization", "x-tenant"]);
    expect(b.headers).toEqual({ x: "y" });
    expect(b.endpoint).toBeUndefined();
    expect(toBody({ ...base, type: "kafka" }, noLB, "", null)).toBe(
      "Kafka needs at least one broker",
    );
  });

  it("parses headers and forwarded headers", () => {
    const b = toBody(base, noLB, "x-api-key: k", null) as DestConfig;
    expect(b.headers).toEqual({ "x-api-key": "k" });
    expect(b.forward_headers).toEqual(["authorization", "x-tenant"]);
    expect(b.load_balance).toBeUndefined();
  });

  it("needs endpoints or DNS to load balance", () => {
    const on = { ...noLB, on: true };
    expect(toBody(base, on, "", null)).toBe("Load balancing needs endpoints or a DNS name");
    const b = toBody(base, { ...on, endpointsText: "a:4317\n\n b:4317" }, "", null) as DestConfig;
    expect(b.load_balance).toEqual({ routing: "trace_id", endpoints: ["a:4317", "b:4317"] });
    const d = toBody(base, { ...on, dns: "svc:4317" }, "", null) as DestConfig;
    expect(d.load_balance).toEqual({ routing: "trace_id", dns: "svc:4317" });
    const i = toBody(base, { ...on, dns: "svc:4317", dnsInterval: "10s" }, "", null) as DestConfig;
    expect(i.load_balance?.dns_interval).toBe("10s");
  });
});

describe("cleanRetry", () => {
  it("drops empty back-off times", () => {
    expect(
      cleanRetry({
        enabled: true,
        initial_interval: " 2s ",
        max_interval: "",
        max_elapsed_time: undefined,
      }),
    ).toEqual({
      enabled: true,
      initial_interval: "2s",
    });
  });
});

describe("shortTimes", () => {
  it("writes the timeout and the retry times short, and adds no key", () => {
    const d = {
      name: "a",
      timeout: "1m0s",
      retry: { initial_interval: "500ms", max_elapsed_time: "2m0s" },
    } as unknown as DestConfig;
    expect(shortTimes(d)).toEqual({
      name: "a",
      timeout: "1m",
      retry: { initial_interval: "500ms", max_elapsed_time: "2m" },
    });
  });
});
