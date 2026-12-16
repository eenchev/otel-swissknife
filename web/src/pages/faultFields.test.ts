import { cleanFaults } from "./faultFields";

describe("cleanFaults", () => {
  it("is undefined when nothing is set", () => {
    expect(cleanFaults(undefined)).toBeUndefined();
    expect(cleanFaults({ latency: "", error_percent: 0, error_code: "internal" })).toBeUndefined();
  });

  it("keeps what is set, with the error code only for errors", () => {
    expect(cleanFaults({ latency: "200ms", error_percent: 10 })).toEqual({
      latency: "200ms",
      error_percent: 10,
      error_code: "unavailable",
    });
    expect(
      cleanFaults({ partial_percent: 5, partial_rejected: 3, error_code: "internal" }),
    ).toEqual({ partial_percent: 5, partial_rejected: 3 });
  });

  it("keeps paused faults", () => {
    expect(cleanFaults({ timeout_percent: 50, disabled: true })).toEqual({
      timeout_percent: 50,
      disabled: true,
    });
  });
});
