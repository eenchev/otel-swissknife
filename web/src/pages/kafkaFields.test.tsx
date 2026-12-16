import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { ReceiverStatus } from "../lib/types";
import { KafkaReceiverCard } from "./kafkaFields";

describe("KafkaReceiverCard", () => {
  it("starts the consumer with the form values", async () => {
    const fetchMock = vi.fn(() => Promise.resolve(new Response("{}")));
    vi.stubGlobal("fetch", fetchMock);
    const r: ReceiverStatus = {
      kind: "kafka",
      running: false,
      config: { listen: "", max_request_mib: 0 },
    };
    const done = vi.fn();
    render(<KafkaReceiverCard r={r} onDone={done} />);
    fireEvent.input(screen.getByPlaceholderText("kafka-1:9092, kafka-2:9092"), {
      target: { value: "k:9092" },
    });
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
});
