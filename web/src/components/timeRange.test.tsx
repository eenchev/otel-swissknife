import { fireEvent, render, screen } from "@testing-library/preact";

import { dayOf, type Range } from "../lib/timeRange";
import { TimeRange } from "./timeRange";

function setup(start: Range = { from: "", to: "" }, label?: string) {
  const got: { r: Range | undefined } = { r: undefined };
  const onChange = (r: Range): void => {
    got.r = r;
  };
  const view = render(<TimeRange value={start} onChange={onChange} label={label} />);
  return { got, view, onChange };
}

const open = (name = "Time range"): void => {
  fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${name}:`) }));
};

describe("TimeRange", () => {
  it("shows the range on the button and clears it", () => {
    const { got, view, onChange } = setup();
    expect(screen.getByRole("button", { name: "Time range: Any time" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Clear time range" })).toBeNull();
    view.rerender(<TimeRange value={{ from: "now-15m", to: "" }} onChange={onChange} />);
    expect(screen.getByText("Last 15 minutes")).toBeTruthy();
    fireEvent.click(screen.getByLabelText("Clear time range"));
    expect(got.r).toEqual({ from: "", to: "" });
  });

  it("a quick range applies at once and closes the panel", () => {
    const { got } = setup();
    open();
    expect(screen.getByRole("dialog")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Last hour" }));
    expect(got.r).toEqual({ from: "now-60m", to: "" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("two calendar taps and the clocks make a custom range", () => {
    const { got } = setup({ from: "", to: "" }, "B");
    open("Time range B");
    const today = new Date();
    const month = dayOf(today).slice(0, 7);
    const label = (d: number): string =>
      `${String(d)} ${today.toLocaleString("en", { month: "short" })} ${String(today.getFullYear())}`;
    expect(screen.getByText("Choose the first day of the range.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: label(3) }));
    expect(screen.getByText(/Choose the last day/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: label(5) }));
    fireEvent.input(screen.getByLabelText("From time B"), { target: { value: "0830" } });
    expect(screen.getByLabelText<HTMLInputElement>("From time B").value).toBe("08:30");
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    expect(got.r).toEqual({ from: `${month}-03T08:30:00`, to: `${month}-05T23:59:59` });
  });

  it("Apply waits for a valid time, and To now drops the To day", () => {
    const { got } = setup({ from: "2026-12-18T08:00:00", to: "2026-12-18T09:00:00" });
    open();
    const apply = screen.getByRole<HTMLButtonElement>("button", { name: "Apply" });
    const clock = screen.getByLabelText("To time");
    fireEvent.input(clock, { target: { value: "07" } });
    fireEvent.blur(clock);
    expect(apply.disabled).toBe(true);
    expect(clock.getAttribute("aria-invalid")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "To now" }));
    expect(screen.getByLabelText<HTMLInputElement>("To time").disabled).toBe(true);
    fireEvent.click(apply);
    expect(got.r).toEqual({ from: "2026-12-18T08:00:00", to: "" });
  });

  it("the month buttons move the calendar", () => {
    setup({ from: "2026-12-18T08:00:00", to: "" });
    open();
    expect(screen.getByRole("group", { name: "December 2026" })).toBeTruthy();
    fireEvent.click(screen.getByLabelText("Next month"));
    expect(screen.getByRole("group", { name: "January 2027" })).toBeTruthy();
    fireEvent.click(screen.getByLabelText("Previous month"));
    fireEvent.click(screen.getByLabelText("Previous month"));
    expect(screen.getByRole("group", { name: "November 2026" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /^From day/ }));
    expect(screen.getByRole("group", { name: "December 2026" })).toBeTruthy();
  });

  it("arrow keys move in the calendar; Escape and Cancel close", () => {
    const { got } = setup({ from: "2026-12-18T08:00:00", to: "" });
    open();
    const day18 = screen.getByRole("button", { name: "18 Dec 2026" });
    day18.focus();
    fireEvent.keyDown(day18, { key: "ArrowRight" });
    expect(document.activeElement?.getAttribute("aria-label")).toBe("19 Dec 2026");
    fireEvent.keyDown(screen.getByRole("button", { name: "19 Dec 2026" }), { key: "ArrowUp" });
    expect(document.activeElement?.getAttribute("aria-label")).toBe("12 Dec 2026");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    open();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(got.r).toBeUndefined();
  });

  it("a press outside closes the panel and leaves the focus", () => {
    setup();
    open();
    fireEvent.pointerDown(document.body);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement?.className).not.toContain("time-btn");
  });

  it("the focus goes to the chosen quick range and back to the button", () => {
    setup({ from: "now-60m", to: "" });
    open();
    expect(document.activeElement?.textContent).toBe("Last hour");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(document.activeElement?.className).toContain("time-btn");
  });
});
