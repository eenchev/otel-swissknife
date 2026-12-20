import { render, screen } from "@testing-library/preact";

import { howOf, modeOf, sendHref } from "../lib/sendMode";
import { ReplayTab } from "./sendTabs";

const CAPS = {
  captures: [
    { id: "c1", name: "all traces", buffered: 3, tail: true },
    { id: "c2", name: "errors", buffered: 0, tail: false },
  ],
};

function stub(): ReturnType<typeof vi.fn> {
  const f = vi.fn((url: string) => {
    if (url.includes("/compose/from-capture")) {
      return Promise.resolve(new Response(JSON.stringify({ signal: "traces", otlp: "{}" })));
    }
    if (url.includes("/captures")) {
      return Promise.resolve(new Response(JSON.stringify(CAPS)));
    }
    return Promise.resolve(new Response(JSON.stringify({ destinations: [], replays: [] })));
  });
  vi.stubGlobal("fetch", f);
  return f;
}

describe("Send tabs", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("reads and links the modes", () => {
    expect(modeOf("replay")).toBe("replay");
    expect(modeOf("bad")).toBe("compose");
    expect(modeOf(null)).toBe("compose");
    // The old Resend and Load tabs open Compose; Load starts as a load run.
    expect(modeOf("resend")).toBe("compose");
    expect(modeOf("load")).toBe("compose");
    expect(howOf("load")).toBe("load");
    expect(howOf("compose")).toBe("once");
    expect(sendHref("logs", "replay", "a b")).toBe(
      "#/composer?signal=logs&mode=replay&capture=a%20b",
    );
  });

  it("opens the replay of the capture in the link", async () => {
    stub();
    render(<ReplayTab signal="traces" capture="c2" />);
    expect(await screen.findByText("Replay errors")).toBeTruthy();
  });

  it("points to the Items view with no captures", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ captures: [] })))),
    );
    render(<ReplayTab signal="logs" capture={null} />);
    expect((await screen.findByText("Open the Items view")).getAttribute("href")).toBe("#/logs");
  });
});
