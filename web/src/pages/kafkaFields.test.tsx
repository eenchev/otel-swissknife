import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { ReceiverStatus } from "../lib/types";
import { KafkaReceiverCard } from "./kafkaFields";

describe("KafkaReceiverCard", () => {
  it("starts the consumer of the config file; the brokers cannot change", async () => {
    const fetchMock = vi.fn(() => Promise.resolve(new Response("{}")));
    vi.stubGlobal("fetch", fetchMock);
    const r: ReceiverStatus = {
      kind: "kafka",
      running: false,
      config: { listen: "", max_request_mib: 0 },
      kafka: {
        brokers: ["k:9092"],
        topics: { traces: "otlp_spans" },
        encoding: "otlp_proto",
        group_id: "otel-swissknife",
        initial_offset: "latest",
      },
    };
    const done = vi.fn();
    render(<KafkaReceiverCard r={r} onDone={done} />);
    const brokers = screen.getByDisplayValue<HTMLInputElement>("k:9092");
    expect(brokers.disabled).toBe(true);
    fireEvent.click(screen.getByText("Start"));
    await waitFor(() => {
      expect(done).toHaveBeenCalled();
    });
    const body = JSON.parse(
      (fetchMock.mock.calls[0] as unknown as [string, { body: string }])[1].body,
    ) as {
      brokers: string[];
      topics: Record<string, string>;
      disabled: boolean;
    };
    expect(body.brokers).toEqual(["k:9092"]);
    expect(body.topics.traces).toBe("otlp_spans");
    expect(body.disabled).toBe(false);
  });

  it("says when the config file has no Kafka receiver", () => {
    const r: ReceiverStatus = {
      kind: "kafka",
      running: false,
      config: { listen: "", max_request_mib: 0 },
    };
    render(<KafkaReceiverCard r={r} onDone={vi.fn()} />);
    expect(screen.getByText(/has no Kafka receiver/)).toBeTruthy();
    expect(screen.queryByText("Start")).toBeNull();
  });
});
