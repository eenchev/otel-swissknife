import { render, screen } from "@testing-library/preact";

import type { CaptureInfo } from "../lib/types";
import { CapturePicker, captureLabel, captureName } from "./capturePicker";

const cap = (p: Partial<CaptureInfo>): CaptureInfo =>
  ({
    id: "c1",
    name: "errors",
    signal: "traces",
    tail: false,
    buffered: 3,
    capacity: 500,
    ...p,
  }) as CaptureInfo;

describe("captureLabel", () => {
  it("names the tail and shows how full the buffer is", () => {
    expect(captureName(cap({ tail: true }))).toBe("Live tail");
    expect(captureLabel(cap({}))).toBe("errors · 3/500 kept");
    expect(captureLabel(cap({ paused: true }), true)).toBe("traces: errors · 3/500 kept · paused");
  });
});

describe("CapturePicker", () => {
  it("lists the first options, then the captures", () => {
    render(
      <CapturePicker
        captures={[cap({})]}
        value=""
        onChange={() => undefined}
        first={[{ value: "", label: "Live tails of all signals" }]}
      />,
    );
    const combo = screen.getByRole("combobox", { name: "Capture" });
    expect(combo.textContent).toContain("Live tails of all signals");
  });
});
