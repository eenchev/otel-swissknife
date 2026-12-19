import {
  addMonths,
  clockOK,
  dayLabel,
  draftOf,
  fromTime,
  localValue,
  monthDays,
  pickDay,
  quickLabel,
  QUICK,
  rangeOf,
  summary,
  toTime,
  typedClock,
} from "./timeRange";

const now = new Date(2026, 11, 19, 10, 30, 0);
const at = (s: string): number => new Date(s).getTime();

describe("fromTime and toTime", () => {
  it("are empty for no value or a bad value", () => {
    expect(fromTime("")).toBeUndefined();
    expect(toTime("")).toBeUndefined();
    expect(toTime("not a time")).toBeUndefined();
  });
  it("make To the end of its second or minute", () => {
    expect(Date.parse(fromTime("2026-12-18T15:42:53") ?? "")).toBe(at("2026-12-18T15:42:53"));
    expect(Date.parse(toTime("2026-12-18T15:42:53") ?? "")).toBe(at("2026-12-18T15:42:53") + 999);
    expect(Date.parse(toTime("2026-12-18T15:42") ?? "")).toBe(at("2026-12-18T15:42") + 59_999);
    expect(Date.parse(toTime("2026-12-18T15:42:53.5") ?? "")).toBe(at("2026-12-18T15:42:53.5"));
  });
  it("read a relative From at each call", () => {
    const got = Date.parse(fromTime("now-15m") ?? "");
    expect(Math.abs(Date.now() - 15 * 60_000 - got)).toBeLessThan(2_000);
  });
});

describe("summary", () => {
  it("names quick ranges, open ends and fixed ranges", () => {
    expect(summary({ from: "", to: "" }, now)).toBe("Any time");
    expect(summary({ from: "now-15m", to: "" }, now)).toBe("Last 15 minutes");
    expect(summary({ from: "now-7m", to: "" }, now)).toBe("Last 7 minutes");
    expect(summary({ from: "2026-12-19T00:00:00", to: "" }, now)).toBe("Today");
    expect(summary({ from: "2026-12-18T00:00:00", to: "2026-12-18T23:59:59" }, now)).toBe(
      "Yesterday",
    );
    expect(summary({ from: "2026-12-19T09:00:00", to: "" }, now)).toBe("09:00:00 → now");
    expect(summary({ from: "2026-12-17T09:00", to: "2026-12-17T10:00:00" }, now)).toBe(
      "17 Dec 09:00:00 → 10:00:00",
    );
    expect(summary({ from: "2026-12-17T09:00:00", to: "2026-12-19T10:00:00" }, now)).toBe(
      "17 Dec 09:00:00 → 19 Dec 10:00:00",
    );
    expect(summary({ from: "", to: "2026-12-19T10:00:00" }, now)).toBe("Until 10:00:00");
    expect(summary({ from: "garbage", to: "2026-13-45T99:00" }, now)).toBe("Any time");
  });
  it("quickLabel finds only quick ranges", () => {
    expect(quickLabel({ from: "now-60m", to: "" }, now)).toBe("Last hour");
    expect(quickLabel({ from: "now-60m", to: "2026-12-19T10:00:00" }, now)).toBeUndefined();
    expect(QUICK[0]?.range(now)).toEqual({ from: "now-5m", to: "" });
  });
});

describe("clock", () => {
  it("adds the colons to typed digits", () => {
    expect(typedClock("1")).toBe("1");
    expect(typedClock("104")).toBe("10:4");
    expect(typedClock("104530")).toBe("10:45:30");
    expect(typedClock("10:45:309")).toBe("10:45:30");
    expect(typedClock("ab12")).toBe("12");
  });
  it("accepts only real times", () => {
    expect(clockOK("10:45")).toBe(true);
    expect(clockOK("23:59:59")).toBe(true);
    expect(clockOK("24:00")).toBe(false);
    expect(clockOK("10:60:00")).toBe(false);
    expect(clockOK("10:4")).toBe(false);
  });
});

describe("draft", () => {
  it("draftOf makes a relative From fixed, with default clocks", () => {
    expect(draftOf({ from: "", to: "" }, now)).toEqual({
      fromDay: "",
      fromClock: "00:00:00",
      toDay: "",
      toClock: "23:59:59",
    });
    expect(draftOf({ from: "now-30m", to: "" }, now)).toMatchObject({
      fromDay: "2026-12-19",
      fromClock: "10:00:00",
    });
    expect(draftOf({ from: "2026-12-18T08:00", to: "2026-12-18T09:15:30" }, now)).toEqual({
      fromDay: "2026-12-18",
      fromClock: "08:00:00",
      toDay: "2026-12-18",
      toClock: "09:15:30",
    });
  });
  it("rangeOf refuses a bad clock or From after To", () => {
    const d = { fromDay: "2026-12-18", fromClock: "08:00", toDay: "", toClock: "23:59:59" };
    expect(rangeOf(d)).toEqual({ from: "2026-12-18T08:00:00", to: "" });
    expect(rangeOf({ ...d, fromClock: "8" })).toBeUndefined();
    expect(rangeOf({ ...d, toDay: "2026-12-17" })).toBeUndefined();
    expect(rangeOf({ ...d, toDay: "2026-12-18", toClock: "25:00" })).toBeUndefined();
    expect(rangeOf({ ...d, fromDay: "" })).toEqual({ from: "", to: "" });
  });
  it("pickDay sets From, then To, and swaps an earlier To day", () => {
    const d = { fromDay: "", fromClock: "00:00:00", toDay: "", toClock: "23:59:59" };
    const one = pickDay(d, "2026-12-10", "from");
    expect(one).toMatchObject({ fromDay: "2026-12-10", toDay: "" });
    expect(pickDay(one, "2026-12-12", "to")).toMatchObject({
      fromDay: "2026-12-10",
      toDay: "2026-12-12",
    });
    expect(pickDay(one, "2026-12-08", "to")).toMatchObject({
      fromDay: "2026-12-08",
      toDay: "2026-12-10",
    });
    expect(pickDay(d, "2026-12-05", "to")).toMatchObject({ fromDay: "2026-12-05", toDay: "" });
  });
});

describe("calendar helpers", () => {
  it("monthDays starts on Monday", () => {
    // 1 December 2026 is a Tuesday.
    const days = monthDays("2026-12");
    expect(days[0]).toBe("");
    expect(days[1]).toBe("2026-12-01");
    expect(days.at(-1)).toBe("2026-12-31");
    expect(monthDays("2026-02").filter(Boolean)).toHaveLength(28);
  });
  it("addMonths crosses years", () => {
    expect(addMonths("2026-12", 1)).toBe("2027-01");
    expect(addMonths("2026-01", -1)).toBe("2025-12");
  });
  it("labels", () => {
    expect(dayLabel("2026-12-09")).toBe("9 Dec 2026");
    expect(localValue(now)).toBe("2026-12-19T10:30:00");
  });
});
