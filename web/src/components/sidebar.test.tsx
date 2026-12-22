import { fireEvent, render, screen } from "@testing-library/preact";

import { forgetAnswers } from "../lib/api";
import { ALL_ON, featuresOf } from "../lib/features";
import type { OpAMPAgents } from "../lib/opampTypes";
import type { Overview } from "../lib/types";
import { SettingsMenu, Sidebar, hasSidebar, SignalChips, pageTitle, viewsOf } from "./sidebar";

describe("Sidebar", () => {
  it("closes on a tap outside the open sidebar", () => {
    const onPick = vi.fn();
    const { container, rerender } = render(
      <Sidebar page="traces" tab="" signal="traces" open={true} onPick={onPick} />,
    );
    const backdrop = container.querySelector(".sidebar-backdrop");
    if (!backdrop) {
      throw new Error("no backdrop");
    }
    fireEvent.click(backdrop);
    expect(onPick).toHaveBeenCalledTimes(1);
    rerender(<Sidebar page="traces" tab="" signal="traces" open={false} onPick={onPick} />);
    expect(container.querySelector(".sidebar-backdrop")).toBeNull();
  });

  it("lists the views of the signal and hides the features that are off", () => {
    render(
      <Sidebar
        page="traces"
        tab="insights"
        signal="traces"
        open={false}
        onPick={() => undefined}
      />,
    );
    expect(screen.getByText("Insights").getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Span metrics").getAttribute("href")).toBe("#/traces?tab=spanmetrics");
    expect(screen.queryByText("Pipeline")).toBeNull();
    expect(screen.queryByText("Send")).toBeNull();
  });

  it("shows the views of the signal", () => {
    render(<Sidebar page="logs" tab="" signal="logs" open onPick={() => undefined} />);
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

  it("puts Overview first of the OTLP tabs and marks it on the overview page", () => {
    render(<SignalChips page="overview" signal="logs" tab="" />);
    const links = screen.getAllByRole("link");
    expect(links[1]?.textContent).toBe("Overview");
    expect(links[1]?.getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Logs").getAttribute("aria-current")).toBeNull();
    expect(screen.queryByText("Cluster")).toBeNull();
  });

  it("puts the page about SwissKnife itself first, with a dot on a problem", async () => {
    let dropped = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(Response.json({ ready: true, inspection: { dropped } }))),
    );
    const { unmount } = render(<SignalChips page="health" signal="logs" tab="" self="health" />);
    const first = (): HTMLElement | undefined => screen.getAllByRole("link")[0];
    expect(first()?.textContent).toBe("Health");
    expect(first()?.getAttribute("aria-current")).toBe("page");
    expect(pageTitle("health", "")).toBe("Health");
    unmount();
    dropped = 3;
    forgetAnswers();
    render(<SignalChips page="overview" signal="logs" tab="" self="health" />);
    await vi.waitFor(() => {
      expect(first()?.textContent).toBe("Health (needs a look)");
    });
    vi.unstubAllGlobals();
  });

  it("names the page Cluster on Main", () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(Response.json({}))),
    );
    const { unmount } = render(<SignalChips page="cluster" signal="logs" tab="" self="cluster" />);
    expect(screen.getByText("Cluster").getAttribute("href")).toBe("#/cluster");
    expect(pageTitle("cluster", "")).toBe("Cluster");
    unmount();
    // The next visit has the tab in its place before the role is known.
    render(<SignalChips page="overview" signal="logs" tab="" self={null} />);
    expect(screen.getAllByRole("link")[0]?.textContent).toBe("Cluster");
    localStorage.clear();
    vi.unstubAllGlobals();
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
    expect(featuresOf(ov, op)).toEqual({ arrow: true, opamp: false, self: "health" });
    expect(featuresOf({ ...ov, destinations: [] }, op).arrow).toBe(false);
    expect(featuresOf({ ...ov, role: "main" }, op).self).toBe("cluster");
  });
});

describe("SettingsMenu", () => {
  it("lists the settings of all signals behind the cog and marks the page", () => {
    render(
      <SettingsMenu
        page="settings"
        signal="logs"
        features={{ arrow: false, opamp: true, self: "health" }}
      />,
    );
    const cog = screen.getByRole("button", { name: "Settings menu" });
    expect(cog.classList.contains("on")).toBe(true);
    fireEvent.click(cog);
    const items = screen.getAllByRole("menuitem").map((a) => a.textContent);
    expect(items).toEqual(["Send a sample", "Test a Collector", "Pipeline", "Agents", "Settings"]);
    expect(screen.getByText("Send a sample").getAttribute("href")).toBe("#/composer?signal=logs");
    expect(screen.getByText("Pipeline").getAttribute("href")).toBe("#/pipeline");
    expect(screen.getByText("Settings").getAttribute("aria-current")).toBe("page");
    fireEvent.click(screen.getByText("Pipeline"));
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("hides Agents when OpAMP is off", () => {
    render(
      <SettingsMenu
        page="overview"
        signal="traces"
        features={{ arrow: false, opamp: false, self: "health" }}
      />,
    );
    const cog = screen.getByRole("button", { name: "Settings menu" });
    expect(cog.classList.contains("on")).toBe(false);
    fireEvent.click(cog);
    expect(screen.queryByText("Agents")).toBeNull();
  });
});

describe("hasSidebar", () => {
  it("shows the sidebar only on a signal page or a trace", () => {
    expect(hasSidebar("traces", "traces")).toBe(true);
    expect(hasSidebar("trace", "traces")).toBe(true);
    expect(hasSidebar("overview", "traces")).toBe(false);
    expect(hasSidebar("composer", "logs")).toBe(false);
  });
});

describe("pageTitle", () => {
  it("names the page and the view", () => {
    expect(pageTitle("traces", "requests")).toBe("Traces: Requests");
    expect(pageTitle("logs", "nope")).toBe("Logs");
    expect(pageTitle("composer", "")).toBe("Send a sample");
    expect(pageTitle("collector", "")).toBe("Test a Collector");
    expect(pageTitle("settings", "")).toBe("Settings");
    expect(pageTitle("other", "")).toBe("Overview");
  });
});
