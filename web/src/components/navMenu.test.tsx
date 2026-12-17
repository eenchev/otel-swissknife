import { fireEvent, render, screen } from "@testing-library/preact";

import { type NavGroup, NavMenu, pageTitle } from "./navMenu";

const GROUPS: NavGroup[] = [
  {
    title: "Home",
    pages: [
      ["overview", "Overview"],
      ["map", "Map"],
    ],
  },
  { title: "Configure", pages: [["settings", "Settings"]] },
];

function pages(): HTMLElement {
  const el = document.getElementById("nav-pages");
  if (!el) {
    throw new Error("no menu");
  }
  return el;
}

describe("pageTitle", () => {
  it("names the page from the menu, or from its key", () => {
    expect(pageTitle(GROUPS, "map")).toBe("Map");
    expect(pageTitle(GROUPS, "trace")).toBe("Trace");
  });
});

describe("NavMenu", () => {
  it("shows the current page and opens the groups", () => {
    render(<NavMenu groups={GROUPS} page="map" />);
    const toggle = screen.getByRole("button", { name: "Pages" });
    expect(toggle.textContent).toContain("Map");
    expect(pages().hidden).toBe(true);
    fireEvent.click(toggle);
    expect(pages().hidden).toBe(false);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("Configure")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Map" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Settings").getAttribute("href")).toBe("#/settings");
  });

  it("closes on a choice, on Escape and on a click outside", () => {
    render(<NavMenu groups={GROUPS} page="overview" />);
    const toggle = screen.getByRole("button", { name: "Pages" });
    fireEvent.click(toggle);
    fireEvent.click(screen.getByText("Settings"));
    expect(pages().hidden).toBe(true);

    fireEvent.click(toggle);
    fireEvent.keyDown(window, { key: "Enter" });
    expect(pages().hidden).toBe(false);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(pages().hidden).toBe(true);

    fireEvent.click(toggle);
    fireEvent.mouseDown(pages());
    expect(pages().hidden).toBe(false);
    fireEvent.mouseDown(document.body);
    expect(pages().hidden).toBe(true);
  });
});
