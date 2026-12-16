import { describe, expect, it } from "vitest";

import type { CaptureInfo } from "../lib/types";
import { blankReplay, replayText } from "./replay";

describe("replay", () => {
  it("describes a spec", () => {
    const s = blankReplay({ id: "c1" } as CaptureInfo);
    expect(s.capture).toBe("c1");
    expect(replayText(s)).toBe("Send through the proxy pipeline at 1x speed, 1 time.");
    expect(replayText({ ...s, destination: "b", speed: 0, rate: 5, loops: 0 })).toBe(
      "Send to b as fast as possible, at most 5 requests/s, until stopped.",
    );
  });
});
