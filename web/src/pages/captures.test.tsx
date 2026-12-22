import { fireEvent, render, screen } from "@testing-library/preact";

import { setMain } from "../lib/features";
import type { CaptureInfo } from "../lib/types";
import { pick as pickOption } from "../testPick";
import { Captures } from "./captures";

const base = { signal: "traces" as const, any: [], limits: {}, paused: false, kept_ratio: 1 };
const LIST: CaptureInfo[] = [
  {
    ...base,
    id: "tail-traces",
    name: "Live tail",
    tail: true,
    match: [],
    matched: 0,
    buffered: 5,
    capacity: 1000,
  },
  {
    ...base,
    id: "c1",
    name: "Errors",
    tail: false,
    match: [{ field: "status", op: "eq", value: "ERROR" }],
    matched: 7,
    buffered: 3,
    capacity: 500,
  },
];

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Captures", () => {
  it("lists the capture filters with their rules", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          new Response(
            JSON.stringify(
              url.includes("/captures?") ? { captures: LIST } : { items: [], total: 0 },
            ),
          ),
        ),
      ),
    );
    render(<Captures signal="traces" initial={null} live={false} />);
    // One picker on top of the list, with how full each buffer is.
    const pick = await screen.findByRole("combobox", { name: "Capture" });
    expect(pick.textContent).toContain("Live tail · 5/1000 kept");
    expect(screen.getByText("The last 1000 spans, no filter.")).toBeTruthy();
    // The live tail has no filter to edit: its main action makes a new one.
    expect(screen.getByRole("button", { name: "New capture filter" })).toBeTruthy();
    const bar = pick.closest(".capture-bar");
    expect(bar?.querySelector("[aria-label='More actions']")).toBeTruthy();
    pickOption(pick, "c1");
    expect(await screen.findByText(/status is ERROR/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Edit filter" })).toBeTruthy();
  });

  it("says on Main that the live tail is a sample, and how old it is", async () => {
    setMain(true);
    const captures = [{ ...LIST[0], newest: "2026-12-22T10:00:00Z" }];
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ captures, items: [] })))),
    );
    render(<Captures signal="traces" initial={null} live={false} />);
    expect(
      await screen.findByText(/A sample of the last spans, no filter.*newest is from/),
    ).toBeTruthy();
    setMain(false);
  });

  it("links Replay to the Send page", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ captures: LIST, items: [] })))),
    );
    render(<Captures signal="traces" initial="c1" live={false} />);
    fireEvent.click(await screen.findByRole("button", { name: "More actions" }));
    expect(screen.getByText("Replay").getAttribute("href")).toBe(
      "#/composer?signal=traces&mode=replay&capture=c1",
    );
  });

  it("opens a new form for another capture, and shows a failed action", async () => {
    const two = { ...LIST[1], id: "c2", name: "Slow" };
    // One answer for the captures, their items, and the meta and attributes of the form.
    const lists = { items: [], fields: [], ops: ["eq"], types: [], resource: [], item: [] };
    const answer = { captures: [...LIST, two], ...lists };
    vi.stubGlobal("fetch", (_: string, o?: RequestInit) =>
      Promise.resolve(
        o?.method === "POST"
          ? new Response('{"error":"storage is down"}', { status: 503 })
          : new Response(JSON.stringify(answer)),
      ),
    );
    render(<Captures signal="traces" initial="c1" live={false} />);
    fireEvent.click(await screen.findByRole("button", { name: "Edit filter" }));
    expect(screen.getByDisplayValue("Errors")).toBeTruthy();
    pickOption(screen.getByRole("combobox", { name: "Capture" }), "c2");
    fireEvent.click(screen.getByRole("button", { name: "Edit filter" }));
    expect(await screen.findByDisplayValue("Slow")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    fireEvent.click(screen.getByText("Pause"));
    expect(await screen.findByText("storage is down")).toBeTruthy();
  });
});
