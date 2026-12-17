import { fireEvent, render, screen } from "@testing-library/preact";

import { KV, ThemeToggle } from "./ui";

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
