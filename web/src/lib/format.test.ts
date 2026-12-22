import {
  fmtCount,
  ago,
  fmtAxis,
  fmtBytes,
  fmtMs,
  fmtNum,
  orDash,
  parseHeaders,
  prettyJSON,
  splitList,
} from "./format";

describe("format", () => {
  it("shortens large numbers", () => {
    expect(fmtNum(12_345)).toBe("12.3k");
    expect(fmtNum(2_500_000)).toBe("2.5M");
    expect(fmtNum(3e9)).toBe("3.0G");
    expect(fmtNum(1.234)).toBe("1.23");
    expect(fmtNum(undefined)).toBe("–");
    expect(fmtNum(Number.NaN)).toBe("–");
  });

  it("formats sizes in binary units", () => {
    expect(fmtBytes(0)).toBe("0 B");
    expect(fmtBytes(512)).toBe("512 B");
    expect(fmtBytes(949.825)).toBe("950 B");
    expect(fmtBytes(1536)).toBe("1.5 KiB");
    expect(fmtBytes(5 * 1024 * 1024)).toBe("5.0 MiB");
  });

  it("says how long ago", () => {
    const now = Date.parse("2026-01-01T00:10:00Z");
    expect(ago(undefined)).toBe("never");
    expect(ago("2026-01-01T00:09:59.5Z", now)).toBe("just now");
    expect(ago("2026-01-01T00:09:30Z", now)).toBe("30s ago");
    expect(ago("2026-01-01T00:05:00Z", now)).toBe("5m ago");
    expect(ago("2025-12-31T22:10:00Z", now)).toBe("2h ago");
  });

  it("parses header lines", () => {
    expect(parseHeaders("x-api-key: abc\n\n bad line \nauthorization: Bearer a:b ")).toEqual({
      "x-api-key": "abc",
      authorization: "Bearer a:b",
    });
  });

  it("splits lists and pretty-prints JSON", () => {
    expect(splitList(" a, b,,c ", ",")).toEqual(["a", "b", "c"]);
    expect(prettyJSON('{"a":1}')).toBe('{\n  "a": 1\n}');
    expect(prettyJSON("not json")).toBe("not json");
    expect(orDash("")).toBe("–");
    expect(orDash("x")).toBe("x");
  });
});

describe("fmtCount", () => {
  it("has no plural for one", () => {
    expect(fmtCount(1, "item")).toBe("1 item");
    expect(fmtCount(0, "item")).toBe("0 items");
    expect(fmtCount(1200, "item")).toBe("1,200 items");
  });
});

describe("fmtAxis", () => {
  it("drops trailing zeros", () => {
    expect(fmtAxis(2.5)).toBe("2.5");
    expect(fmtAxis(1.25)).toBe("1.25");
    expect(fmtAxis(0)).toBe("0");
    expect(fmtAxis(5)).toBe("5");
    expect(fmtAxis(3e9)).toBe("3G");
    expect(fmtAxis(12_345)).toBe("12.3k");
    expect(fmtAxis(10.5)).toBe("10.5");
  });
});

describe("fmtMs", () => {
  it("shows a very short time as < 0.1 ms", () => {
    expect(fmtMs(0.0016)).toBe("< 0.1 ms");
    expect(fmtMs(20.63)).toBe("20.6 ms");
    expect(fmtMs(0)).toBe("–");
  });
});
