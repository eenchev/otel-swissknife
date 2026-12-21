import { render } from "@testing-library/preact";
import { SidebarButton, layoutClass } from "./app";

describe("layoutClass", () => {
  it("has no sidebar column on a page with no sidebar, and folds it on request", () => {
    expect(layoutClass(false, false)).toBe("layout no-side");
    expect(layoutClass(false, true)).toBe("layout no-side");
    expect(layoutClass(true, true)).toBe("layout side-folded");
    expect(layoutClass(true, false)).toBe("layout");
  });
});

describe("SidebarButton", () => {
  const button = (side: boolean, setFolded = vi.fn()): HTMLButtonElement => {
    vi.stubGlobal("matchMedia", () => ({ matches: false }));
    const { getByRole } = render(
      <SidebarButton menu={[false, vi.fn()]} fold={[false, setFolded]} side={side} />,
    );
    return getByRole("button") as HTMLButtonElement;
  };
  it("keeps its place on a page with no sidebar, but it is off", () => {
    const setFolded = vi.fn();
    const b = button(false, setFolded);
    expect(b.disabled).toBe(true);
    expect(b.title).toBe("This page has no sidebar");
    expect(b.getAttribute("aria-expanded")).toBe("false");
    b.click();
    expect(setFolded).not.toHaveBeenCalled();
  });
  it("folds the sidebar of a wide screen", () => {
    const setFolded = vi.fn();
    const b = button(true, setFolded);
    expect(b.getAttribute("aria-expanded")).toBe("true");
    b.click();
    expect(setFolded).toHaveBeenCalledWith(true);
  });
});
