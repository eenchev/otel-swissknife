import type { DestStatus, ReceiverStatus } from "../lib/types";
import { stageOf, summaryOf } from "./pipeline";

describe("pipeline", () => {
  it("sums up each stage", () => {
    const receivers = [
      { kind: "grpc", running: true, config: { listen: ":4317" } },
      { kind: "http", running: false, config: { listen: ":4318" } },
    ] as ReceiverStatus[];
    expect(summaryOf("receivers", { receivers })).toEqual(["2 receivers · 1 down", true]);
    expect(summaryOf("transforms", {})).toEqual(["none", false]);
    expect(summaryOf("sampling", { sampling: { head: { sampling_percentage: 10 } } })[0]).toBe(
      "head 10%",
    );
    expect(summaryOf("sampling", {})[0]).toContain("off");
    const destinations = [{ health: "failing" }, { health: "ok" }] as DestStatus[];
    expect(summaryOf("destinations", { destinations })).toEqual([
      "2 destinations · 1 failing",
      true,
    ]);
    // A destination that sent nothing yet is idle, not failing.
    const idle = [{ health: "idle" }, { health: "disabled" }] as DestStatus[];
    expect(summaryOf("destinations", { destinations: idle })).toEqual(["2 destinations", false]);
  });

  it("opens the receivers for an unknown stage", () => {
    expect(stageOf("nope")).toBe("receivers");
  });
});
