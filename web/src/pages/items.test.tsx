import { fireEvent, render, screen } from "@testing-library/preact";

import type { CaptureInfo, CapturedItem, ItemPage } from "../lib/types";
import { ItemBrowser } from "./items";

const item: CapturedItem = {
  seq: 7,
  signal: "logs",
  captured: new Date().toISOString(),
  service: "cart",
  name: "request handled",
  type: "INFO",
  item: { body: "request handled" },
  resource: {},
  scope: {},
};

const capture = {
  id: "tail-logs",
  tail: true,
  signal: "logs",
  matched: 1,
  buffered: 1,
} as CaptureInfo;

describe("ItemBrowser", () => {
  it("keeps the list still while the pointer is on it", async () => {
    const page: ItemPage = { items: [item], total: 1 };
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(page)))),
    );
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    const cell = await screen.findByText("cart");
    const wrap = cell.closest(".table-wrap");
    if (!wrap) {
      throw new Error("no table");
    }
    fireEvent.mouseEnter(wrap);
    expect(screen.getByText(/paused while the pointer is on the list/)).toBeTruthy();
    fireEvent.mouseLeave(wrap);
    expect(screen.queryByText(/paused while the pointer/)).toBeNull();
    fireEvent.click(cell);
    expect(await screen.findAllByText("request handled")).toBeTruthy();
  });
});

describe("item list keyboard", () => {
  it("opens a row with Enter and moves with the arrow keys", async () => {
    const { rowKey } = await import("./items");
    document.body.innerHTML =
      "<table><tbody><tr tabindex='0' id='a'></tr><tr tabindex='0' id='b'></tr></tbody></table>";
    const a = document.querySelector<HTMLElement>("#a");
    if (!a) {
      throw new Error("no row");
    }
    const open = vi.fn();
    const ev = (key: string): KeyboardEvent => {
      const e = new KeyboardEvent("keydown", { key, cancelable: true });
      Object.defineProperty(e, "currentTarget", { value: a });
      Object.defineProperty(e, "target", { value: a });
      return e;
    };
    rowKey(ev("Enter"), open);
    expect(open).toHaveBeenCalledTimes(1);
    rowKey(ev("ArrowDown"), open);
    expect(document.activeElement?.id).toBe("b");
  });
});
