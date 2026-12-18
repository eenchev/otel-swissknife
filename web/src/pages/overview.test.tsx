import { render, screen } from "@testing-library/preact";

import type { ReceiverStatus } from "../lib/types";
import { Receivers, enabled } from "./overview";

function rec(kind: string, running: boolean, error?: string): ReceiverStatus {
  return { kind, running, error, config: { listen: "", max_request_mib: 16 } };
}

describe("enabled", () => {
  it("is true for a running or a failed receiver", () => {
    expect(enabled(rec("grpc", true))).toBe(true);
    expect(enabled(rec("http", false, "bind: address in use"))).toBe(true);
    expect(enabled(rec("arrow", false))).toBe(false);
  });
});

describe("Receivers", () => {
  it("shows only the receivers that are on", () => {
    render(
      <Receivers
        receivers={[rec("grpc", true), rec("kafka", false), rec("http", false, "boom")]}
      />,
    );
    expect(screen.getByText("OTLP/gRPC")).toBeTruthy();
    expect(screen.getByText("OTLP/HTTP")).toBeTruthy();
    expect(screen.getByText("boom")).toBeTruthy();
    expect(screen.queryByText("Kafka")).toBeNull();
  });

  it("tells when no receiver is on", () => {
    render(<Receivers receivers={[rec("arrow", false)]} />);
    expect(screen.getByText("No receiver is on.")).toBeTruthy();
  });
});
