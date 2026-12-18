import { render, screen } from "@testing-library/preact";

import type { ReceiverStatus, SignalSummary } from "../lib/types";
import { Receivers, SignalCard, enabled } from "./overview";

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

describe("SignalCard", () => {
  it("puts each stat label and value in its own one-line cell", () => {
    const s: SignalSummary = {
      signal: "metrics",
      item_noun: "data points",
      items_per_sec: 4,
      requests_per_sec: 1,
      items: 1216,
      error_items: 0,
      rejected: 0,
      bytes: 1024,
      history: [],
    };
    const { container } = render(<SignalCard s={s} />);
    const labels = [...container.querySelectorAll(".signal-stats .label")].map(
      (e) => e.textContent,
    );
    const values = [...container.querySelectorAll(".signal-stats .value")].map(
      (e) => e.textContent,
    );
    expect(labels).toEqual(["data points/s", "requests/s", "total"]);
    expect(values).toEqual(["4", "1", "1,216"]);
  });
});
