import { act, fireEvent, render, screen } from "@testing-library/preact";

import { forgetAnswers } from "../lib/api";
import { pick } from "../testPick";
import { Cluster } from "./cluster";
import { refreshMs } from "./clusterRefresh";

const read = new Date(2026, 11, 22, 20, 12, 38, 500).toISOString();

/** stub answers the summary and counts its calls; fail() makes it fail from now on. */
function stub(heartbeatS = 10): { calls: () => number; fail: () => void } {
  let calls = 0;
  let broken = false;
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) => {
      if (!url.endsWith("/cluster")) {
        return Promise.resolve(Response.json({ total: 0, instances: [], read }));
      }
      calls++;
      if (broken) {
        return Promise.resolve(Response.json({ error: "no storage" }, { status: 500 }));
      }
      return Promise.resolve(
        Response.json({
          read,
          instances: {},
          partitions: 1,
          leased_partitions: 1,
          pending_events: 0,
          storage: { type: "file" },
          show_gone_ns: 3600e9,
          status_interval_ns: heartbeatS * 1e9,
        }),
      );
    }),
  );
  return {
    calls: () => calls,
    fail: () => {
      broken = true;
    },
  };
}

const wait = (ms: number): Promise<void> =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
const list = (): HTMLElement => screen.getByRole("combobox", { name: /Auto-refresh/ });

describe("the refresh of the Cluster page", () => {
  beforeEach(() => {
    localStorage.clear();
    forgetAnswers();
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("refreshes each 30 seconds and shows the time of the data", async () => {
    const s = stub();
    render(<Cluster live />);
    await wait(100);
    expect(screen.getByText("As of 20:12:38")).toBeTruthy();
    expect(list().textContent).toContain("30s");
    expect(s.calls()).toBe(1);
    await wait(29_000);
    expect(s.calls()).toBe(1);
    await wait(2000);
    expect(s.calls()).toBe(2);
  });

  it("keeps the interval that the user chose, and Off stops the refresh", async () => {
    const s = stub();
    const { unmount } = render(<Cluster live />);
    await wait(100);
    pick(list(), "10000");
    await wait(1500);
    const before = s.calls();
    await wait(10_500);
    expect(s.calls()).toBe(before + 1);
    pick(list(), "0");
    await wait(1500);
    const off = s.calls();
    await wait(120_000);
    expect(s.calls()).toBe(off);
    unmount();
    render(<Cluster live />);
    await wait(100);
    expect(list().textContent).toContain("Off");
  });

  it("refreshes with the button while the pages are paused", async () => {
    const s = stub();
    render(<Cluster live={false} />);
    await wait(60_000);
    expect(s.calls()).toBe(1);
    const select = list();
    expect((select as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await wait(100);
    expect(s.calls()).toBe(2);
    await wait(60_000);
    expect(s.calls()).toBe(2);
  });

  it("keeps the data and tells the error when a refresh fails", async () => {
    const s = stub();
    render(<Cluster live />);
    await wait(2000);
    s.fail();
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await wait(100);
    expect(screen.getByText("The refresh failed: no storage")).toBeTruthy();
    expect(screen.getByText("As of 20:12:38")).toBeTruthy();
  });

  it("offers nothing faster than the heartbeat of the processes", async () => {
    stub(60);
    render(<Cluster live />);
    await wait(100);
    const select = list();
    expect(select.textContent).toContain("1m");
    expect(select.textContent).not.toContain("30s");
  });
});

describe("refreshMs", () => {
  it("is never faster than the heartbeat", () => {
    expect(refreshMs(0, 60_000)).toBe(0);
    expect(refreshMs(30_000, 2000)).toBe(30_000);
    expect(refreshMs(10_000, 45_000)).toBe(60_000);
    expect(refreshMs(30_000, 1_200_000)).toBe(1_200_000);
  });
});
