import { render } from "@testing-library/preact";
import { describe, expect, it } from "vitest";

import type { SpanRow } from "../lib/trace";
import type { CapturedItem } from "../lib/types";
import { Row, sevState } from "./trace";

const log = (type: string, error = false): CapturedItem => ({ type, error }) as CapturedItem;

describe("trace view", () => {
  it("colors a log record by its severity", () => {
    expect(sevState(log("ERROR", true))).toBe("error");
    expect(sevState(log("WARN"))).toBe("warn");
    expect(sevState(log("warning"))).toBe("warn");
    expect(sevState(log("INFO"))).toBe("disabled");
  });

  it("keeps a log mark after the last span on the track", () => {
    const s = {
      id: "a",
      depth: 0,
      start: 0,
      dur: 100,
      logs: [150, -5, 50],
      r: { name: "GET /", service: "svc", error: false },
    } as unknown as SpanRow;
    const { container } = render(<Row s={s} total={100} open={false} onOpen={() => undefined} />);
    const lefts = [...container.querySelectorAll<HTMLElement>(".wf-log")].map((e) => e.style.left);
    expect(lefts).toEqual(["100%", "0%", "50%"]);
  });
});
