import { fireEvent, render, screen } from "@testing-library/preact";

import { pick } from "../testPick";
import { fromTime, localValue, normalize, TimeRange, toTime, type Range } from "./timeRange";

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

describe("normalize", () => {
  const now = new Date(2026, 11, 18, 9, 0, 0);
  it("reads a date and time with a space or T, or a time of today", () => {
    expect(normalize("", now)).toBe("");
    expect(normalize(" 2026-12-18 10:00 ", now)).toBe("2026-12-18T10:00");
    expect(normalize("2026-12-18T10:00:30", now)).toBe("2026-12-18T10:00:30");
    expect(normalize("10:05:07", now)).toBe("2026-12-18T10:05:07");
  });
  it("refuses text that is not a time", () => {
    expect(normalize("yesterday", now)).toBeUndefined();
    expect(normalize("2026-12-18", now)).toBeUndefined();
    expect(normalize("2026-13-45 99:99", now)).toBeUndefined();
  });
  it("localValue gives the local time with seconds", () => {
    expect(localValue(now)).toBe("2026-12-18T09:00:00");
  });
});

describe("TimeRange fields", () => {
  it("marks bad text and sends nothing, and shows outside changes", () => {
    const onChange = vi.fn();
    const { rerender } = render(
      <TimeRange value={{ from: "", to: "" }} onChange={onChange} label="A" />,
    );
    const from = screen.getByLabelText("From A");
    fireEvent.input(from, { target: { value: "soon" } });
    expect(from.getAttribute("aria-invalid")).toBe("true");
    expect(onChange).not.toHaveBeenCalled();
    rerender(
      <TimeRange value={{ from: "2026-12-18T10:00:00", to: "" }} onChange={onChange} label="A" />,
    );
    expect((from as HTMLInputElement).value).toBe("2026-12-18 10:00:00");
    expect(from.getAttribute("aria-invalid")).toBeNull();
  });
  it("a quick range sets From to minutes ago and clears To", () => {
    let got: Range = { from: "", to: "2026-12-18T10:00:00" };
    render(
      <TimeRange
        value={got}
        onChange={(r) => {
          got = r;
        }}
      />,
    );
    const before = Date.now();
    pick(screen.getByRole("combobox", { name: "Quick range" }), "15");
    const from = new Date(got.from).getTime();
    expect(got.to).toBe("");
    expect(Math.abs(before - 15 * 60_000 - from)).toBeLessThan(5_000);
  });
});
