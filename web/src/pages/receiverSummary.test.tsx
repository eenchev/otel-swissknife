import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { ReceiverStatus } from "../lib/types";
import { ReceiverSummary, receiverTitle, summaryRows } from "./receiverSummary";

const http: ReceiverStatus = {
  kind: "http",
  running: true,
  address: "127.0.0.1:4318",
  config: {
    listen: "127.0.0.1:4318",
    max_request_size: "16MiB",
    cors: { allowed_origins: ["https://a"] },
  },
};

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("summaryRows", () => {
  it("has the listen address, the size limit and CORS", () => {
    expect(summaryRows(http)).toEqual([
      ["Listen", "127.0.0.1:4318"],
      ["Max request", "16MiB"],
      ["CORS", "https://a"],
    ]);
  });

  it("has the brokers, the topics and the group of Kafka", () => {
    const k = {
      kind: "kafka",
      running: true,
      config: { listen: "", max_request_size: "0MiB" },
      kafka: {
        brokers: ["b:9092"],
        topics: { traces: "t", logs: "l" },
        encoding: "otlp_proto",
        group_id: "g",
        initial_offset: "latest",
      },
    } as ReceiverStatus;
    expect(summaryRows(k)).toEqual([
      ["Brokers", "b:9092"],
      ["Topics", "t, l"],
      ["Group", "g"],
    ]);
    expect(summaryRows({ ...k, kafka: undefined })).toEqual([]);
  });

  it("has no size limit for a UDP receiver and shows the Arrow streams", () => {
    const udp = {
      ...http,
      kind: "jaeger_compact",
      config: { listen: ":6831", max_request_size: "0MiB" },
    };
    expect(summaryRows(udp)).toEqual([["Listen", ":6831"]]);
    const arrow = {
      ...http,
      kind: "arrow",
      config: { listen: ":4319", max_request_size: "1MiB", max_streams: -1 },
    };
    expect(summaryRows(arrow)).toContainEqual(["Max streams", "no limit"]);
  });
});

describe("ReceiverSummary", () => {
  it("opens the form with Edit and stops from the ⋯ menu", async () => {
    const bodies: unknown[] = [];
    vi.stubGlobal("fetch", (_url: string, init?: RequestInit) => {
      bodies.push(JSON.parse(init?.body as string));
      return Promise.resolve(new Response("{}"));
    });
    const onEdit = vi.fn();
    const onDone = vi.fn();
    render(
      <ReceiverSummary r={http} title={receiverTitle("http")} onEdit={onEdit} onDone={onDone} />,
    );
    expect(screen.getByText("OTLP/HTTP receiver")).toBeTruthy();
    expect(screen.getByText("listening")).toBeTruthy();
    fireEvent.click(screen.getByText("Edit"));
    expect(onEdit).toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    fireEvent.click(screen.getByText("Stop"));
    await waitFor(() => {
      expect(onDone).toHaveBeenCalled();
    });
    expect(bodies[0]).toMatchObject({ listen: "127.0.0.1:4318", enabled: false });
  });

  it("starts a stopped receiver", async () => {
    vi.stubGlobal("fetch", () => Promise.reject(new Error("port in use")));
    render(
      <ReceiverSummary
        r={{ ...http, running: false }}
        title="x"
        onEdit={() => undefined}
        onDone={() => undefined}
      />,
    );
    expect(screen.getByText("stopped")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    fireEvent.click(screen.getByText("Start"));
    expect(await screen.findByText(/port in use/)).toBeTruthy();
  });
});
