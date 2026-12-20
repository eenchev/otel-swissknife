import { act, render, screen } from "@testing-library/preact";
import type { JSX } from "preact";

import {
  type ItemQuery,
  type LiveFeed,
  applyMsg,
  fromPage,
  queryParams,
  STREAM_WAIT,
  resetStreamSupport,
  useItemFeed,
} from "./itemFeed";
import type { ItemRow, StreamMsg } from "./types";

const row = (seq: number, status = "ok"): ItemRow => ({
  seq,
  signal: "traces",
  captured: "2026-12-20T10:00:00Z",
  name: "s" + String(seq),
  type: "server",
  status,
  item: {},
});

const msg = (m: Partial<StreamMsg>): StreamMsg => ({
  reset: false,
  items: [],
  total: 0,
  fast: false,
  rate: 1,
  rate_limit: 50,
  ...m,
});

const EMPTY: LiveFeed = {
  rows: [],
  nextBefore: 0,
  rate: 0,
  rateLimit: 0,
  notes: [],
  fast: false,
  loaded: false,
};

const Q: ItemQuery = {
  q: "",
  status: "",
  errorsOnly: false,
  traceId: "",
  service: "cart",
  name: "",
  from: "",
  to: "",
};

describe("applyMsg", () => {
  it("resets, adds new rows on top, updates answers and keeps a cap", () => {
    let f = applyMsg(
      EMPTY,
      msg({ reset: true, items: [row(2, "pending"), row(1)], next_before: 1 }),
    );
    expect(f.rows.map((r) => r.seq)).toEqual([2, 1]);
    expect(f.nextBefore).toBe(1);
    f = applyMsg(f, msg({ items: [row(4), row(3)], updates: [{ seq: 2, status: "error" }] }), 3);
    expect(f.rows.map((r) => r.seq)).toEqual([4, 3, 2]);
    expect(f.rows[2]?.status).toBe("error");
    expect(f.nextBefore).toBe(2); // the cap cut the list: older rows page from there
    f = applyMsg(f, msg({ fast: true, rate: 900 }));
    expect(f.fast).toBe(true);
    expect(f.rows).toEqual([]);
  });
});

describe("fromPage", () => {
  it("is fast above the limit, but not with an end time", () => {
    const p = { items: [row(1)], total: 1, rate: 80, rate_limit: 50 };
    expect(fromPage(p, false).fast).toBe(true);
    expect(fromPage(p, true).fast).toBe(false);
    expect(fromPage({ ...p, rate_limit: 0 }, false).fast).toBe(false);
  });
});

describe("queryParams", () => {
  it("has only the set filters", () => {
    expect(queryParams(Q, { limit: "5" }).toString()).toBe("limit=5&service=cart");
  });
});

// FakeSource stands in for EventSource.
class FakeSource {
  static last: FakeSource | undefined;
  onerror: (() => void) | null = null;
  closed = false;
  private listeners: ((e: MessageEvent<string>) => void)[] = [];
  constructor(readonly url: string) {
    FakeSource.last = this;
  }
  addEventListener(_t: string, fn: (e: MessageEvent<string>) => void): void {
    this.listeners.push(fn);
  }
  send(m: StreamMsg): void {
    for (const fn of this.listeners) {
      fn({ data: JSON.stringify(m) } as MessageEvent<string>);
    }
  }
  close(): void {
    this.closed = true;
  }
}

function Show(): JSX.Element {
  const { feed } = useItemFeed("tail-traces", Q, true);
  return <p>{feed.loaded ? feed.rows.map((r) => r.name).join(",") : "loading"}</p>;
}

describe("useItemFeed", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    resetStreamSupport(false);
  });

  it("follows the stream", async () => {
    vi.stubGlobal("EventSource", FakeSource);
    resetStreamSupport(true);
    render(<Show />);
    const es = FakeSource.last;
    expect(es?.url).toBe("/api/v1/captures/tail-traces/stream?limit=200&service=cart");
    await act(() => {
      es?.send(msg({ reset: true, items: [row(1)] }));
    });
    expect(await screen.findByText("s1")).toBeTruthy();
    await act(() => {
      es?.send(msg({ items: [row(2)] }));
    });
    expect(await screen.findByText("s2,s1")).toBeTruthy();
  });

  it("polls the rows when the stream sends nothing", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    vi.stubGlobal("EventSource", FakeSource);
    resetStreamSupport(true);
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify({ items: [row(6)], total: 1, rate: 0, rate_limit: 50 })),
        ),
      ),
    );
    render(<Show />);
    await act(() => {
      vi.advanceTimersByTime(STREAM_WAIT);
    });
    vi.useRealTimers();
    expect(await screen.findByText("s6")).toBeTruthy();
    expect(FakeSource.last?.closed).toBe(true);
  });

  it("polls the rows when the stream fails at once", async () => {
    vi.stubGlobal("EventSource", FakeSource);
    resetStreamSupport(true);
    const fetcher = vi.fn(() =>
      Promise.resolve(
        new Response(JSON.stringify({ items: [row(5)], total: 1, rate: 0, rate_limit: 50 })),
      ),
    );
    vi.stubGlobal("fetch", fetcher);
    render(<Show />);
    await act(() => {
      FakeSource.last?.onerror?.();
    });
    expect(await screen.findByText("s5")).toBeTruthy();
    expect(FakeSource.last?.closed).toBe(true);
    expect(String((fetcher.mock.calls[0] as unknown[])[0])).toContain(
      "/rows?limit=200&service=cart",
    );
  });
});
