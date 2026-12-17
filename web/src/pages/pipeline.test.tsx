import { route } from "../app";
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
  });

  it("keeps the old links", () => {
    expect(stageOf("nope")).toBe("receivers");
    const [page, q] = route("destinations", new URLSearchParams());
    expect(page).toBe("pipeline");
    expect(q.get("stage")).toBe("destinations");
    expect(route("map", new URLSearchParams())[0]).toBe("overview");
    expect(route("send", new URLSearchParams())[0]).toBe("composer");
  });
});
