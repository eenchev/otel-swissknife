import { fireEvent, render, screen } from "@testing-library/preact";

import { Banner, CloseButton, ErrorBanner, HeadAction, KV, NumberField, ThemeToggle } from "./ui";

describe("ThemeToggle", () => {
  beforeEach(() => {
    localStorage.clear();
    delete document.documentElement.dataset.theme;
  });

  it("cycles auto, light and dark", () => {
    render(<ThemeToggle />);
    const button = screen.getByRole("button");
    expect(button.title).toBe("Theme: auto (as the system). Click for light.");
    fireEvent.click(button);
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(localStorage.getItem("osk-theme")).toBe("light");
    fireEvent.click(button);
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(button.title).toBe("Theme: dark. Click for auto.");
    fireEvent.click(button);
    expect(document.documentElement.dataset.theme).toBeUndefined();
    expect(localStorage.getItem("osk-theme")).toBeNull();
  });

  it("starts from the saved theme", () => {
    localStorage.setItem("osk-theme", "dark");
    render(<ThemeToggle />);
    expect(screen.getByRole("button").title).toContain("Theme: dark");
  });
});

describe("KV", () => {
  it("lists sorted keys and JSON for objects", () => {
    const { container } = render(<KV obj={{ b: { x: 1 }, a: "one" }} />);
    expect(container.textContent).toBe('aoneb{"x":1}');
  });
});

describe("HeadAction", () => {
  it("is a button with an icon and a label", () => {
    const fn = vi.fn();
    render(<HeadAction icon="clear" label="Clear" onClick={fn} />);
    const b = screen.getByRole("button", { name: "Clear" });
    expect(b.querySelector("svg")).not.toBeNull();
    fireEvent.click(b);
    expect(fn).toHaveBeenCalledOnce();
  });

  it("is a link when it has an href", () => {
    render(<HeadAction icon="manage" label="Manage" href="#/pipeline" />);
    expect(screen.getByRole("link", { name: "Manage" }).getAttribute("href")).toBe("#/pipeline");
  });
});

describe("CloseButton", () => {
  it("is an icon button named Close", () => {
    const fn = vi.fn();
    render(<CloseButton onClick={fn} />);
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(fn).toHaveBeenCalledOnce();
  });
});

describe("NumberField", () => {
  it("shows an empty field for 0 with its meaning, and the unit", () => {
    const got: number[] = [];
    render(
      <NumberField
        label="Duration"
        unit="s"
        none="no limit"
        value={0}
        onChange={(v) => got.push(v)}
      />,
    );
    const input = screen.getByLabelText<HTMLInputElement>("Duration");
    expect(input.value).toBe("");
    expect(input.placeholder).toBe("no limit");
    expect(screen.getByText("s")).toBeTruthy();
    fireEvent.input(input, { target: { value: "30" } });
    fireEvent.input(input, { target: { value: "-1" } });
    expect(got).toEqual([30, 0]);
  });
});

describe("Banner", () => {
  it("is an alert for an error and a status for a note", () => {
    render(<ErrorBanner text="it failed" />);
    expect(screen.getByRole("alert").textContent).toBe("it failed");
    render(<Banner>a note</Banner>);
    expect(screen.getByRole("status").textContent).toBe("a note");
  });
});
