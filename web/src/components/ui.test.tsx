import { fireEvent, render, screen } from "@testing-library/preact";

import { KV, ThemeToggle } from "./ui";

describe("ThemeToggle", () => {
  beforeEach(() => {
    localStorage.clear();
    delete document.documentElement.dataset.theme;
  });

  it("switches between auto, light and dark", () => {
    render(<ThemeToggle />);
    expect(screen.getByText("auto").className).toBe("on");
    fireEvent.click(screen.getByText("dark"));
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(localStorage.getItem("osk-theme")).toBe("dark");
    fireEvent.click(screen.getByText("light"));
    expect(document.documentElement.dataset.theme).toBe("light");
    fireEvent.click(screen.getByText("auto"));
    expect(document.documentElement.dataset.theme).toBeUndefined();
    expect(localStorage.getItem("osk-theme")).toBeNull();
  });

  it("starts from the saved theme", () => {
    localStorage.setItem("osk-theme", "dark");
    render(<ThemeToggle />);
    expect(screen.getByText("dark").className).toBe("on");
  });
});

describe("KV", () => {
  it("lists sorted keys and JSON for objects", () => {
    const { container } = render(<KV obj={{ b: { x: 1 }, a: "one" }} />);
    expect(container.textContent).toBe('aoneb{"x":1}');
  });
});
