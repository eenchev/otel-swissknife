import { fireEvent, render, screen } from "@testing-library/preact";

import type { ReceiverStatus } from "../lib/types";
import { OffReceivers, ReceiverCard, configured, offItem } from "./receiverInfo";

function rec(kind: string, listen: string, kafka?: unknown): ReceiverStatus {
  return {
    kind,
    running: false,
    config: { listen, max_request_size: "16MiB" },
    kafka,
  } as unknown as ReceiverStatus;
}

describe("configured", () => {
  it("is true for a receiver in the config file", () => {
    expect(configured(rec("grpc", "127.0.0.1:4317"))).toBe(true);
    expect(configured(rec("arrow", ""))).toBe(false);
    expect(configured(rec("kafka", "", { brokers: ["k:9092"] }))).toBe(true);
    expect(configured(rec("kafka", ""))).toBe(false);
  });
});

describe("offItem", () => {
  it("tells the setting and the next step", () => {
    expect(offItem("arrow")).toEqual({
      title: "OTel Arrow receiver (also OTLP/gRPC)",
      setting: "receivers.arrow.listen: 0.0.0.0:4319",
      then: "reload the config",
    });
    expect(offItem("kafka").setting).toBe("receivers.kafka");
    expect(offItem("opamp").then).toBe("restart the proxy");
    expect(offItem("other").title).toBe("other");
  });
});

describe("OffReceivers", () => {
  it("lists what is off in one card", () => {
    render(<OffReceivers kinds={["jaeger_binary", "opamp"]} />);
    expect(screen.getByText("Off in the config file (2)")).toBeTruthy();
    expect(screen.getByText("receivers.jaeger_binary.listen: 0.0.0.0:6832")).toBeTruthy();
    expect(screen.getByText("OpAMP server")).toBeTruthy();
    expect(screen.getAllByText("off")).toHaveLength(2);
  });

  it("shows nothing when all are on", () => {
    const { container } = render(<OffReceivers kinds={[]} />);
    expect(container.textContent).toBe("");
  });
});

describe("ReceiverCard", () => {
  it("stays open with the error when Apply fails", async () => {
    vi.stubGlobal("fetch", () =>
      Promise.resolve(new Response(JSON.stringify({ error: "port in use" }), { status: 400 })),
    );
    const done = vi.fn();
    render(<ReceiverCard r={rec("grpc", "127.0.0.1:4317")} onDone={done} />);
    fireEvent.click(screen.getByRole("button", { name: /Apply|Start|Restart/ }));
    expect(await screen.findByText("port in use")).toBeTruthy();
    expect(done).not.toHaveBeenCalled();
  });
});
