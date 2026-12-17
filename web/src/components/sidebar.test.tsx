import { render, screen } from "@testing-library/preact";

import { ALL_ON, featuresOf } from "../lib/features";
import type { OpAMPAgents } from "../lib/opampTypes";
import type { Overview } from "../lib/types";
import { Sidebar, SignalChips, viewsOf } from "./sidebar";

describe("Sidebar", () => {
  it("lists the views of the signal and hides the features that are off", () => {
    render(
      <Sidebar
        page="traces"
        tab="insights"
        signal="traces"
        features={{ arrow: false, opamp: false }}
        open={false}
        onPick={() => undefined}
      />,
    );
    expect(screen.getByText("Insights").getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Span metrics").getAttribute("href")).toBe("#/traces?tab=spanmetrics");
    expect(screen.queryByText("Agents")).toBeNull();
    expect(screen.getByText("Send").getAttribute("href")).toBe("#/composer");
  });

  it("shows Agents when OpAMP is on", () => {
    render(
      <Sidebar
        page="overview"
        tab=""
        signal="logs"
        features={ALL_ON}
        open
        onPick={() => undefined}
      />,
    );
    expect(screen.getByText("Agents")).toBeTruthy();
    expect(screen.queryByText("Span metrics")).toBeNull();
    expect(viewsOf("profiles").map((v) => v.key)).toContain("functions");
  });
});

describe("SignalChips", () => {
  it("keeps the view when the next signal has it", () => {
    render(<SignalChips signal="traces" tab="spanmetrics" active />);
    expect(screen.getByText("Traces").getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Logs").getAttribute("href")).toBe("#/logs?tab=captures");
    expect(screen.getByText("Traces").getAttribute("href")).toBe("#/traces?tab=spanmetrics");
  });
});

describe("featuresOf", () => {
  it("turns on Arrow and OpAMP from the config", () => {
    expect(featuresOf(null, null)).toEqual(ALL_ON);
    const ov = {
      receivers: [{ kind: "arrow", running: false, config: { listen: "" } }],
      destinations: [{ config: { type: "arrow" } }],
    } as unknown as Overview;
    const op = { enabled: false, agents: [] } as OpAMPAgents;
    expect(featuresOf(ov, op)).toEqual({ arrow: true, opamp: false });
    expect(featuresOf({ ...ov, destinations: [] }, op).arrow).toBe(false);
  });
});
