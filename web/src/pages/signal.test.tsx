import { tabOf } from "./signal";

describe("tabOf", () => {
  it("takes the tab of the URL when the signal has it", () => {
    expect(tabOf("metrics", "breakdown")).toBe("breakdown");
    expect(tabOf("traces", "insights")).toBe("insights");
    expect(tabOf("traces", "spanmetrics")).toBe("spanmetrics");
    expect(tabOf("logs", "spanmetrics")).toBe("captures");
    expect(tabOf("profiles", "functions")).toBe("functions");
    expect(tabOf("logs", "requests")).toBe("requests");
  });

  it("falls back to the captures", () => {
    expect(tabOf("logs", "sampling")).toBe("captures");
    expect(tabOf("metrics", "functions")).toBe("captures");
    expect(tabOf("traces", null)).toBe("captures");
  });
});
