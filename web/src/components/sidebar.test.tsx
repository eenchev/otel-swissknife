import { fireEvent, render, screen } from "@testing-library/preact";

import { ALL_ON, featuresOf } from "../lib/features";
import type { OpAMPAgents } from "../lib/opampTypes";
import type { Overview } from "../lib/types";
import { Sidebar, SignalChips, pageTitle, viewsOf } from "./sidebar";

describe("Sidebar", () => {
  it("closes on a tap outside the open sidebar", () => {
    const onPick = vi.fn();
    const { container, rerender } = render(
      <Sidebar
        page="traces"
        tab=""
        signal="traces"
        features={ALL_ON}
        open={true}
        onPick={onPick}
      />,
    );
    const backdrop = container.querySelector(".sidebar-backdrop");
    if (!backdrop) {
      throw new Error("no backdrop");
    }
    fireEvent.click(backdrop);
    expect(onPick).toHaveBeenCalledTimes(1);
    rerender(
      <Sidebar
        page="traces"
        tab=""
        signal="traces"
        features={ALL_ON}
        open={false}
        onPick={onPick}
      />,
    );
    expect(container.querySelector(".sidebar-backdrop")).toBeNull();
  });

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
    expect(screen.getByText("Send").getAttribute("href")).toBe("#/composer?signal=traces");
  });

  it("shows the views of the signal", () => {
    render(
      <Sidebar
        page="logs"
        tab=""
        signal="logs"
        features={ALL_ON}
        open
        onPick={() => undefined}
      />,
    );
    expect(screen.getByText("Items")).toBeTruthy();
    expect(screen.queryByText("Span metrics")).toBeNull();
    expect(viewsOf("profiles").map((v) => v.key)).toContain("functions");
  });
});

describe("SignalChips", () => {
  it("keeps the view when the next signal has it", () => {
    render(<SignalChips page="traces" signal="traces" tab="spanmetrics" />);
    expect(screen.getByText("Traces").getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Logs").getAttribute("href")).toBe("#/logs?tab=captures");
    expect(screen.getByText("Traces").getAttribute("href")).toBe("#/traces?tab=spanmetrics");
  });

  it("puts Overview first and marks it on the overview page", () => {
    render(<SignalChips page="overview" signal="logs" tab="" />);
    const links = screen.getAllByRole("link");
    expect(links[0]?.textContent).toBe("Overview");
    expect(links[0]?.getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Logs").getAttribute("aria-current")).toBeNull();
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

describe("Configure", () => {
  it("puts the settings of all signals in the sidebar", () => {
    render(
      <Sidebar
        page="settings"
        tab=""
        signal="traces"
        features={{ arrow: false, opamp: true }}
        open={false}
        onPick={() => undefined}
      />,
    );
    expect(screen.getByText("Pipeline").getAttribute("href")).toBe("#/pipeline");
    expect(screen.getByText("Agents")).toBeTruthy();
    expect(screen.getByText("Settings").getAttribute("aria-current")).toBe("page");
    // A page of no signal shows no signal views.
    expect(screen.queryByText("Items")).toBeNull();
    expect(screen.queryByText("Tail sampling")).toBeNull();
  });
});

describe("pageTitle", () => {
  it("names the page and the view", () => {
    expect(pageTitle("traces", "requests")).toBe("Traces: Requests");
    expect(pageTitle("logs", "nope")).toBe("Logs");
    expect(pageTitle("composer", "")).toBe("Send");
    expect(pageTitle("settings", "")).toBe("Settings");
    expect(pageTitle("other", "")).toBe("Overview");
  });
});
