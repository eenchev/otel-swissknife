import { act, fireEvent, render, screen } from "@testing-library/preact";

import { isMac, isModKey, modKey } from "../lib/keys";
import { Palette, commands, match } from "./palette";

describe("keys", () => {
  it("uses ⌘ on a Mac and Ctrl on Linux and Windows", () => {
    expect(isMac({ platform: "MacIntel", userAgent: "" })).toBe(true);
    expect(isMac({ platform: "Win32", userAgent: "" })).toBe(false);
    expect(isMac({ platform: "", userAgent: "X11; Linux x86_64" })).toBe(false);
    expect(modKey(true)).toBe("⌘");
    expect(modKey(false)).toBe("Ctrl+");
    const k = (o: KeyboardEventInit): KeyboardEvent =>
      new KeyboardEvent("keydown", { key: "k", ...o });
    expect(isModKey(k({ metaKey: true }), "k", true)).toBe(true);
    expect(isModKey(k({ ctrlKey: true }), "k", true)).toBe(false);
    expect(isModKey(k({ ctrlKey: true }), "k", false)).toBe(true);
    expect(isModKey(k({ metaKey: true }), "k", false)).toBe(false);
  });
});

describe("palette", () => {
  it("finds pages, views, lenses and trace ids", () => {
    const all = commands(() => undefined);
    expect(match(all, "logs pii").map((c) => c.href)).toEqual(["#/logs?tab=insights&lens=pii"]);
    expect(match(all, "pipeline dest")[0]?.href).toBe("#/pipeline?stage=destinations");
    const id = "0123456789abcdef0123456789abcdef";
    expect(match(all, id)[0]?.href).toBe("#/trace?id=" + id);
  });

  it("opens with the shortcut and goes to the chosen entry", () => {
    render(<Palette toggleLive={() => undefined} />);
    expect(screen.queryByRole("dialog")).toBeNull();
    void act(() => {
      fireEvent.keyDown(window, { key: "k", ctrlKey: true, metaKey: true });
    });
    expect(screen.queryByRole("dialog")).toBeNull();
    void act(() => {
      fireEvent.keyDown(window, { key: "k", ctrlKey: !isMac(), metaKey: isMac() });
    });
    const input = screen.getByRole("combobox");
    fireEvent.input(input, { target: { value: "settings" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(location.hash).toBe("#/settings");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("runs an action", () => {
    const toggle = vi.fn();
    render(<Palette toggleLive={toggle} />);
    void act(() => {
      fireEvent.keyDown(window, { key: "k", ctrlKey: !isMac(), metaKey: isMac() });
    });
    const input = screen.getByRole("combobox");
    fireEvent.input(input, { target: { value: "pause" } });
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "ArrowUp" });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(toggle).toHaveBeenCalled();
  });

  it("keeps the focus inside and gives it back on close", () => {
    render(
      <>
        <button>before</button>
        <Palette toggleLive={() => undefined} />
      </>,
    );
    const before = screen.getByText("before");
    before.focus();
    void act(() => {
      fireEvent.keyDown(window, { key: "k", ctrlKey: !isMac(), metaKey: isMac() });
    });
    const input = screen.getByRole("combobox");
    expect(document.activeElement).toBe(input);
    fireEvent.keyDown(input, { key: "Tab" });
    expect(document.activeElement).toBe(input);
    void act(() => {
      fireEvent.keyDown(input, { key: "Escape" });
    });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(before);
  });

  it("closes only itself on Esc, not the page below it", () => {
    render(<Palette toggleLive={() => undefined} />);
    const below = vi.fn();
    window.addEventListener("keydown", below);
    void act(() => {
      fireEvent.keyDown(window, { key: "k", ctrlKey: !isMac(), metaKey: isMac() });
    });
    below.mockClear();
    void act(() => {
      fireEvent.keyDown(screen.getByRole("combobox"), { key: "Escape" });
    });
    window.removeEventListener("keydown", below);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(below).not.toHaveBeenCalled();
  });
});
