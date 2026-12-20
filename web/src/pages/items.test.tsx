import { fireEvent, render, screen } from "@testing-library/preact";

import type { CaptureInfo, CapturedItem, ItemRow, RowPage } from "../lib/types";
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

const row: ItemRow = {
  seq: 7,
  signal: "logs",
  captured: item.captured,
  service: "cart",
  name: "request handled",
  type: "INFO",
  status: "ok",
  item: {},
};

const page = (rows: ItemRow[], more: Partial<RowPage> = {}): RowPage => ({
  items: rows,
  total: rows.length,
  rate: 0,
  rate_limit: 50,
  ...more,
});

// answer is a fetch stub: the whole item for an item URL, else the rows.
function answer(rows: (url: string) => unknown) {
  return vi.fn((url: string) =>
    Promise.resolve(new Response(JSON.stringify(/\/items\/\d+$/.test(url) ? item : rows(url)))),
  );
}

const capture = {
  id: "tail-logs",
  tail: true,
  signal: "logs",
  matched: 1,
  buffered: 1,
} as CaptureInfo;

describe("ItemBrowser", () => {
  it("keeps the list still while the pointer is on it", async () => {
    vi.stubGlobal(
      "fetch",
      answer(() => page([row])),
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

describe("Filters menu", () => {
  it("keeps the less used filters in one menu and counts the set ones", async () => {
    location.hash = "#/logs";
    const fetcher = answer(() => page([]));
    vi.stubGlobal("fetch", fetcher);
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    expect(screen.queryByLabelText("Trace id")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Filters" }));
    fireEvent.input(screen.getByLabelText("Trace id"), { target: { value: " abc " } });
    fireEvent.click(screen.getByText("errors only"));
    expect(screen.getByRole("button", { name: "Filters (2)" })).toBeTruthy();
    await vi.waitFor(() => {
      const urls = fetcher.mock.calls.map((c) => String((c as unknown[])[0]));
      expect(urls.some((u) => u.includes("trace_id=abc") && u.includes("errors=1"))).toBe(true);
    });
    fireEvent.click(screen.getByText("Clear filters"));
    expect(screen.getByRole("button", { name: "Filters" })).toBeTruthy();
    location.hash = "";
  });
});

describe("shared item link", () => {
  it("loads and opens the item of the URL, also when the list does not have it", async () => {
    location.hash = "#/logs?item=99";
    const fetcher = vi.fn((url: string) =>
      Promise.resolve(
        new Response(
          JSON.stringify(
            url.includes("/items/99") ? { ...item, seq: 99, name: "shared one" } : page([row]),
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
  const newest = page([row], { total: 2, next_before: 7 });
  const older = { ...row, seq: 3, service: "billing" };
  it("adds the older page under the newest one", async () => {
    location.hash = "#/logs";
    const fetcher = vi.fn((url: string) =>
      Promise.resolve(
        new Response(
          JSON.stringify(url.includes("before=7") ? page([older], { total: 2 }) : newest),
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
  it("sends the picked range to the API and keeps it in the URL", async () => {
    location.hash = "#/logs";
    const fetcher = answer(() => page([row]));
    vi.stubGlobal("fetch", fetcher);
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    await screen.findByText("cart");
    fireEvent.click(screen.getByRole("button", { name: "Time range: Any time" }));
    fireEvent.click(screen.getByRole("button", { name: "Last 15 minutes" }));
    await vi.waitFor(() => {
      expect(fetcher.mock.calls.some(([u]) => u.includes("from="))).toBe(true);
    });
    expect(location.hash).toContain("from=now-15m");
    location.hash = "";
  });
});

describe("fast feed", () => {
  const groups = {
    window: 60,
    groups: [{ service: "cart", name: "GET /cart", count: 6000, errors: 60, rate: 100 }],
    more: 0,
    rate: 120,
    rate_limit: 50,
  };
  it("shows the largest groups, and a click filters by one", async () => {
    location.hash = "#/logs";
    const fetcher = answer((url) =>
      url.includes("/groups")
        ? groups
        : url.includes("service=cart")
          ? page([row], { rate: 10 })
          : page([row], { rate: 120 }),
    );
    vi.stubGlobal("fetch", fetcher);
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    expect(await screen.findByText(/too fast to list live/)).toBeTruthy();
    fireEvent.click(await screen.findByText("GET /cart"));
    expect(await screen.findByText("request handled")).toBeTruthy();
    const urls = fetcher.mock.calls.map((c) => String((c as unknown[])[0]));
    expect(
      urls.some((u) => u.includes("/rows") && u.includes("service=cart") && u.includes("name=GET")),
    ).toBe(true);
    expect(location.hash).toContain("service=cart");
    fireEvent.click(screen.getByRole("button", { name: "Remove the filter service cart" }));
    expect(await screen.findByText(/too fast to list live/)).toBeTruthy();
    location.hash = "";
  });
  it("takes a snapshot, and goes back to the groups", async () => {
    location.hash = "#/logs";
    vi.stubGlobal(
      "fetch",
      answer((url) => (url.includes("/groups") ? groups : page([row], { rate: 120 }))),
    );
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    fireEvent.click(await screen.findByText("Show a snapshot"));
    expect(await screen.findByText("cart")).toBeTruthy();
    expect(screen.getByText(/Snapshot at/)).toBeTruthy();
    fireEvent.click(screen.getByText("Back to the groups"));
    expect(await screen.findByText(/too fast to list live/)).toBeTruthy();
    location.hash = "";
  });
  it("asks for a filter when far too fast", async () => {
    vi.stubGlobal(
      "fetch",
      answer((url) => (url.includes("/groups") ? groups : page([row], { rate: 5000 }))),
    );
    render(<ItemBrowser capture={capture} signal="logs" live={false} />);
    expect(await screen.findByText(/add a filter to see items/)).toBeTruthy();
    expect(screen.queryByText("Show a snapshot")).toBeNull();
  });
});
