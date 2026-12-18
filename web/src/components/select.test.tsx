import { fireEvent, render, screen } from "@testing-library/preact";
import { useState } from "preact/hooks";

import { match, place, Select, step, type SelectOption } from "./select";

const OPTS: SelectOption[] = [
  { value: "", label: "Role" },
  { value: "service", label: "Service" },
  { value: "sender", label: "Sender", disabled: true },
  { value: "receiver", label: "Receiver" },
  { value: "sdk", label: "SDK" },
];

function Host(props: { onChange?: (v: string) => void; inLabel?: boolean }): preact.JSX.Element {
  const [v, setV] = useState("");
  const sel = (
    <Select
      aria-label={props.inLabel ? undefined : "Role"}
      value={v}
      options={OPTS}
      onChange={(x) => {
        setV(x);
        props.onChange?.(x);
      }}
    />
  );
  return props.inLabel ? (
    <label>
      Role
      {sel}
    </label>
  ) : (
    sel
  );
}

const combo = (): HTMLElement => screen.getByRole("combobox", { name: "Role" });
const key = (k: string, extra: Record<string, unknown> = {}): void => {
  fireEvent.keyDown(combo(), { key: k, ...extra });
  fireEvent.keyUp(combo(), { key: k });
};

describe("Select", () => {
  it("shows the current label and opens a listbox on click", () => {
    render(<Host />);
    expect(combo().textContent).toContain("Role");
    expect(combo().getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(combo());
    expect(combo().getAttribute("aria-expanded")).toBe("true");
    const list = screen.getByRole("listbox");
    expect(combo().getAttribute("aria-controls")).toBe(list.id);
    expect(screen.getAllByRole("option")).toHaveLength(5);
    expect(screen.getByRole("option", { name: "Role" }).getAttribute("aria-selected")).toBe("true");
  });

  it("chooses an option with the mouse and gives the focus back", () => {
    const fn = vi.fn();
    render(<Host onChange={fn} />);
    fireEvent.click(combo());
    fireEvent.click(screen.getByText("Receiver", { selector: "[role=option]" }));
    expect(fn).toHaveBeenCalledWith("receiver");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(combo().textContent).toContain("Receiver");
    expect(document.activeElement).toBe(combo());
  });

  it("ignores a click on a disabled option", () => {
    const fn = vi.fn();
    render(<Host onChange={fn} />);
    fireEvent.click(combo());
    fireEvent.click(screen.getByText("Sender", { selector: "[role=option]" }));
    expect(fn).not.toHaveBeenCalled();
    expect(screen.getByRole("listbox")).toBeTruthy();
  });

  it("moves with the arrow keys, skips disabled options and chooses on Enter", () => {
    const fn = vi.fn();
    render(<Host onChange={fn} />);
    key("ArrowDown");
    expect(screen.getByRole("listbox")).toBeTruthy();
    key("ArrowDown");
    key("ArrowDown");
    const active = combo().getAttribute("aria-activedescendant") ?? "";
    expect(document.getElementById(active)?.textContent).toContain("Receiver");
    key("Enter");
    expect(fn).toHaveBeenCalledWith("receiver");
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("goes to the ends with Home and End, and chooses on Tab", () => {
    const fn = vi.fn();
    render(<Host onChange={fn} />);
    key(" ");
    key("End");
    key("Home");
    key("End");
    fireEvent.keyDown(combo(), { key: "Tab" });
    expect(fn).toHaveBeenCalledWith("sdk");
  });

  it("closes on Escape without a change", () => {
    const fn = vi.fn();
    render(<Host onChange={fn} />);
    key("ArrowDown");
    key("ArrowDown");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(fn).not.toHaveBeenCalled();
  });

  it("jumps to a typed letter, closed or open", () => {
    const fn = vi.fn();
    vi.useFakeTimers();
    render(<Host onChange={fn} />);
    key("r");
    expect(fn).toHaveBeenLastCalledWith("receiver");
    vi.advanceTimersByTime(600);
    key("ArrowDown");
    key("s");
    key("Enter");
    expect(fn).toHaveBeenLastCalledWith("sdk");
    vi.useRealTimers();
  });

  it("does not open again when an option in a label is clicked", () => {
    render(<Host inLabel />);
    const c = screen.getByRole("combobox", { name: /Role/ });
    fireEvent.click(c);
    fireEvent.click(screen.getByText("SDK", { selector: "[role=option]" }));
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(c.textContent).toContain("SDK");
  });

  it("closes on a second click and on a click outside", () => {
    render(<Host />);
    fireEvent.click(combo());
    fireEvent.click(combo());
    expect(screen.queryByRole("listbox")).toBeNull();
    fireEvent.click(combo());
    fireEvent.mouseDown(document.body);
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("does not open when disabled", () => {
    render(<Select aria-label="Role" value="" options={OPTS} disabled onChange={vi.fn()} />);
    expect(combo()).toHaveProperty("disabled", true);
  });
});

describe("step and match", () => {
  it("skips disabled options and stops at the ends", () => {
    expect(step(OPTS, 1, 1)).toBe(3);
    expect(step(OPTS, 3, -1)).toBe(1);
    expect(step(OPTS, 4, 1)).toBe(4);
    expect(step(OPTS, 0, -1)).toBe(0);
  });
  it("finds the next label that starts with the text, wrapping round", () => {
    expect(match(OPTS, 0, "s")).toBe(1);
    expect(match(OPTS, 1, "s")).toBe(4);
    expect(match(OPTS, 4, "se")).toBe(1);
    expect(match(OPTS, 0, "x")).toBe(-1);
  });
});

describe("place", () => {
  const btnAt = (top: number): Element => {
    const b = document.createElement("button");
    b.getBoundingClientRect = () =>
      ({ top, bottom: top + 30, left: 10, right: 110, width: 100, height: 30 }) as DOMRect;
    return b;
  };
  it("opens below the button when there is room", () => {
    const p = place(btnAt(100));
    expect(p.top).toBe("134px");
    expect(p.bottom).toBeUndefined();
  });
  it("opens above the button near the bottom, with top auto so the list is not squashed", () => {
    const p = place(btnAt(innerHeight - 40));
    expect(p.top).toBe("auto");
    expect(p.bottom).toBe("44px");
  });
});
