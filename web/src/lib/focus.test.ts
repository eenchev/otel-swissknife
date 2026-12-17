import { focusables, menuKey, overlayOpen, trapTab } from "./focus";
import { rowKey } from "./keys";

function key(k: string, target: HTMLElement, shiftKey = false): KeyboardEvent {
  const e = new KeyboardEvent("keydown", { key: k, shiftKey, cancelable: true });
  Object.defineProperty(e, "currentTarget", { value: target });
  Object.defineProperty(e, "target", { value: target });
  return e;
}

function el(id: string): HTMLElement {
  const e = document.getElementById(id);
  if (!e) {
    throw new Error("no " + id);
  }
  return e;
}

describe("trapTab", () => {
  it("keeps the focus inside the dialog", () => {
    document.body.innerHTML =
      "<button id='out'></button><div id='d'><input id='a'><button id='b'></button>" +
      "<button id='c' disabled></button></div>";
    const d = el("d");
    expect(focusables(d).map((x) => x.id)).toEqual(["a", "b"]);
    el("b").focus();
    trapTab(key("Tab", d), d);
    expect(document.activeElement?.id).toBe("a");
    trapTab(key("Tab", d, true), d);
    expect(document.activeElement?.id).toBe("b");
    el("out").focus();
    trapTab(key("Tab", d), d);
    expect(document.activeElement?.id).toBe("a");
    const other = key("Enter", d);
    trapTab(other, d);
    expect(other.defaultPrevented).toBe(false);
  });

  it("stops Tab in a dialog with nothing to focus", () => {
    document.body.innerHTML = "<div id='d'></div>";
    const e = key("Tab", el("d"));
    trapTab(e, el("d"));
    expect(e.defaultPrevented).toBe(true);
  });
});

describe("menuKey", () => {
  it("moves with the arrow keys, Home and End, and wraps", () => {
    document.body.innerHTML =
      "<div id='m'><button role='menuitem' id='a'></button><a role='menuitem' href='#' id='b'></a>" +
      "<button role='menuitem' id='c'></button></div>";
    const m = el("m");
    el("a").focus();
    menuKey(key("ArrowDown", m), m);
    expect(document.activeElement?.id).toBe("b");
    menuKey(key("End", m), m);
    expect(document.activeElement?.id).toBe("c");
    menuKey(key("ArrowDown", m), m);
    expect(document.activeElement?.id).toBe("a");
    menuKey(key("ArrowUp", m), m);
    expect(document.activeElement?.id).toBe("c");
    menuKey(key("Home", m), m);
    expect(document.activeElement?.id).toBe("a");
    const other = key("x", m);
    menuKey(other, m);
    expect(other.defaultPrevented).toBe(false);
  });

  it("does nothing in an empty menu", () => {
    document.body.innerHTML = "<div id='m'></div>";
    const e = key("ArrowDown", el("m"));
    menuKey(e, el("m"));
    expect(e.defaultPrevented).toBe(false);
  });
});

describe("overlayOpen", () => {
  it("sees an open popover", () => {
    document.body.innerHTML = "<span></span>";
    expect(overlayOpen()).toBe(false);
    document.body.innerHTML = "<span class='popover'></span>";
    expect(overlayOpen()).toBe(true);
  });
});

describe("rowKey", () => {
  it("opens a row with Enter or Space and moves with the arrow keys", () => {
    document.body.innerHTML =
      "<table><tbody><tr tabindex='0' id='a'><td><button id='in'></button></td></tr>" +
      "<tr tabindex='0' id='b'></tr></tbody></table>";
    const open = vi.fn();
    rowKey(key("Enter", el("a")), open);
    rowKey(key(" ", el("a")), open);
    expect(open).toHaveBeenCalledTimes(2);
    rowKey(key("ArrowDown", el("a")), open);
    expect(document.activeElement?.id).toBe("b");
    rowKey(key("ArrowUp", el("b")), open);
    expect(document.activeElement?.id).toBe("a");
    // A key on a button inside the row is for the button.
    const e = new KeyboardEvent("keydown", { key: "Enter" });
    Object.defineProperty(e, "currentTarget", { value: el("a") });
    Object.defineProperty(e, "target", { value: el("in") });
    rowKey(e, open);
    expect(open).toHaveBeenCalledTimes(2);
  });
});
