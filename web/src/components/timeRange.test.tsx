import { fireEvent, render, screen } from "@testing-library/preact";

import { fromTime, TimeRange, toTime, type Range } from "./timeRange";

describe("fromTime and toTime", () => {
  it("are empty for no value or a bad value", () => {
    expect(fromTime("")).toBeUndefined();
    expect(toTime("")).toBeUndefined();
    expect(toTime("not a time")).toBeUndefined();
  });
  it("make To the end of its second or minute", () => {
    const at = (s: string): number => new Date(s).getTime();
    expect(Date.parse(fromTime("2026-12-18T15:42:53") ?? "")).toBe(at("2026-12-18T15:42:53"));
    expect(Date.parse(toTime("2026-12-18T15:42:53") ?? "")).toBe(at("2026-12-18T15:42:53") + 999);
    expect(Date.parse(toTime("2026-12-18T15:42") ?? "")).toBe(at("2026-12-18T15:42") + 59_999);
    expect(Date.parse(toTime("2026-12-18T15:42:53.5") ?? "")).toBe(at("2026-12-18T15:42:53.5"));
  });
});

describe("TimeRange", () => {
  it("changes From and To, and clears both", () => {
    let got: Range = { from: "", to: "" };
    const onChange = (r: Range): void => {
      got = r;
    };
    const { rerender } = render(<TimeRange value={got} onChange={onChange} />);
    expect(screen.queryByRole("button", { name: "Clear time range" })).toBeNull();
    fireEvent.input(screen.getByLabelText("From"), { target: { value: "2026-12-18T10:00:30" } });
    expect(got).toEqual({ from: "2026-12-18T10:00:30", to: "" });
    rerender(<TimeRange value={got} onChange={onChange} />);
    fireEvent.click(screen.getByLabelText("Clear time range"));
    expect(got).toEqual({ from: "", to: "" });
  });
});
