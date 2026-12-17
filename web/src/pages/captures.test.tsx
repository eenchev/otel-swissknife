import { render, screen } from "@testing-library/preact";

import type { CaptureInfo } from "../lib/types";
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
    await screen.findByText("Capture filters (2)");
    expect(screen.getByText("no filter: everything")).toBeTruthy();
    expect(screen.getByText("status eq ERROR")).toBeTruthy();
    expect(screen.getByText("7 matched · 3/500 kept")).toBeTruthy();
    expect(screen.getByText("+ New capture filter")).toBeTruthy();
  });
});
