import { fireEvent, render, screen } from "@testing-library/preact";

import { Help, Lock, More } from "./popover";
import { ErrorBanner } from "./ui";

describe("Help", () => {
  it("opens on click, links the doc and closes on Escape", () => {
    render(<Help doc="capture.md">Each filter keeps items.</Help>);
    expect(screen.queryByText("Each filter keeps items.")).toBeNull();
    fireEvent.click(screen.getByLabelText("Help"));
    expect(screen.getByText("Each filter keeps items.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Docs" }).getAttribute("href")).toContain(
      "docs/capture.md",
    );
    expect(screen.getByRole("dialog").className).toBe("popover has-doc");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByText("Each filter keeps items.")).toBeNull();
    expect(document.activeElement).toBe(screen.getByLabelText("Help"));
  });

  it("closes on a click outside", () => {
    render(<Help>text</Help>);
    fireEvent.click(screen.getByLabelText("Help"));
    expect(screen.getByRole("dialog").className).toBe("popover");
    fireEvent.mouseDown(document.body);
    expect(screen.queryByText("text")).toBeNull();
  });
});

describe("More", () => {
  it("runs an action and closes", () => {
    const fn = vi.fn();
    render(
      <More actions={[{ label: "Clear", onClick: fn }, false, { label: "Export", href: "/x" }]} />,
    );
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.getByText("Export").getAttribute("href")).toBe("/x");
    fireEvent.click(screen.getByText("Clear"));
    expect(fn).toHaveBeenCalled();
    expect(screen.queryByText("Export")).toBeNull();
  });
});

describe("More with the keyboard", () => {
  it("focuses the first item, moves with the arrows and gives the focus back", async () => {
    render(
      <More
        actions={[
          { label: "Clear", onClick: vi.fn() },
          { label: "Export", href: "/x" },
        ]}
      />,
    );
    const btn = screen.getByLabelText("More actions");
    fireEvent.click(btn);
    await vi.waitFor(() => {
      expect(document.activeElement?.textContent).toBe("Clear");
    });
    fireEvent.keyDown(screen.getByRole("menu"), { key: "ArrowDown" });
    expect(document.activeElement?.textContent).toBe("Export");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(btn);
    fireEvent.click(btn);
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Tab" });
    expect(screen.queryByRole("menu")).toBeNull();
  });
});

describe("Lock and links", () => {
  it("tells where the value comes from", () => {
    render(<Lock />);
    expect(screen.getByRole("img").getAttribute("title")).toContain("config file");
  });

  it("makes https links in errors clickable", () => {
    render(<ErrorBanner text="See https://github.com/x#readme for more." />);
    expect(screen.getByRole("link").getAttribute("href")).toBe("https://github.com/x#readme");
  });
});
