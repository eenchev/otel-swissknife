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

describe("shared item link", () => {
  it("loads and opens the item of the URL, also when the list does not have it", async () => {
    location.hash = "#/logs?item=99";
    const fetcher = vi.fn((url: string) =>
      Promise.resolve(
        new Response(
          JSON.stringify(
            url.includes("/items/99")
              ? { ...item, seq: 99, name: "shared one" }
              : { items: [item], total: 1 },
          ),
        ),
      ),
    );
    vi.stubGlobal("fetch", fetcher);
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    expect(await screen.findAllByText("shared one")).toBeTruthy();
    expect(fetcher.mock.calls.some(([u]) => u.includes("/captures/tail-logs/items/99"))).toBe(true);
    expect(location.hash).toContain("item=99");
    location.hash = "";
  });
});

describe("older items", () => {
  const newest: ItemPage = { items: [item], total: 2, next_before: 7 };
  const older = { ...item, seq: 3, service: "billing" };
  it("adds the older page under the newest one", async () => {
    location.hash = "#/logs";
    const fetcher = vi.fn((url: string) =>
      Promise.resolve(
        new Response(
          JSON.stringify(url.includes("before=7") ? { items: [older], total: 2 } : newest),
        ),
      ),
    );
    vi.stubGlobal("fetch", fetcher);
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    fireEvent.click(await screen.findByText("Load 200 older items"));
    expect(await screen.findByText("billing")).toBeTruthy();
    expect(screen.getByText("cart")).toBeTruthy();
    expect(screen.queryByText("Load 200 older items")).toBeNull();
  });
  it("says when the older page does not load", async () => {
    location.hash = "#/logs";
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          url.includes("before=7")
            ? new Response(JSON.stringify({ error: "not in the recording" }), { status: 404 })
            : new Response(JSON.stringify(newest)),
        ),
      ),
    );
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    fireEvent.click(await screen.findByText("Load 200 older items"));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByText("Load 200 older items")).toBeTruthy();
  });
});

describe("time range", () => {
  it("sends From and To to the API and keeps them in the URL", async () => {
    location.hash = "#/logs";
    const fetcher = vi.fn((_url: string) =>
      Promise.resolve(new Response(JSON.stringify({ items: [item], total: 1 }))),
    );
    vi.stubGlobal("fetch", fetcher);
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    await screen.findByText("cart");
    fireEvent.input(screen.getByLabelText("From"), { target: { value: "2026-12-18T10:00:00" } });
    fireEvent.input(screen.getByLabelText("To"), { target: { value: "2026-12-18T11:00:00" } });
    const want = (u: string): boolean =>
      u.includes(`from=${encodeURIComponent(new Date("2026-12-18T10:00:00").toISOString())}`) &&
      u.includes("to=");
    await vi.waitFor(() => {
      expect(fetcher.mock.calls.some(([u]) => want(u))).toBe(true);
    });
    expect(location.hash).toContain("from=2026-12-18T10");
    location.hash = "";
  });

  it("loads only the last of quick From changes, as from calendar clicks", async () => {
    location.hash = "#/logs";
    const fetcher = vi.fn((_url: string) =>
      Promise.resolve(new Response(JSON.stringify({ items: [item], total: 1 }))),
    );
    vi.stubGlobal("fetch", fetcher);
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    await screen.findByText("cart");
    const day = (d: number): string => `2026-12-${String(d)}T10:00:00`;
    for (const d of [10, 11, 12]) {
      fireEvent.input(screen.getByLabelText("From"), { target: { value: day(d) } });
    }
    const has = (d: number): boolean =>
      fetcher.mock.calls.some(([u]) =>
        u.includes(`from=${encodeURIComponent(new Date(day(d)).toISOString())}`),
      );
    await vi.waitFor(() => {
      expect(has(12)).toBe(true);
    });
    expect(has(10) || has(11)).toBe(false);
    location.hash = "";
  });
});
