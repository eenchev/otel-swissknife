import { fireEvent, render, screen } from "@testing-library/preact";

import { OpAMPClientCard } from "../pages/opampClient";
import { ResponseMode } from "../pages/responseMode";
import { SelfMetricsCard } from "../pages/selfMetrics";
import { ClusterSettings } from "../pages/clusterSettings";
import { Managed, ManagedSections } from "./managed";

function stub(answers: Record<string, unknown>): void {
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve(new Response(JSON.stringify(answers[url.replace("/api/v1", "")] ?? {}))),
    ),
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Managed", () => {
  const form = (managed: string[]) => (
    <ManagedSections.Provider value={managed}>
      <Managed section="limits" class="stack">
        <button>Apply</button>
      </Managed>
    </ManagedSections.Provider>
  );

  it("turns the controls off, with a note, only for its section", () => {
    const { rerender } = render(form(["processors"]));
    expect(screen.queryByText(/Managed by OpAMP/)).toBeNull();
    expect(screen.getByRole<HTMLFieldSetElement>("group").disabled).toBe(false);
    rerender(form(["limits"]));
    expect(screen.getByText(/Managed by OpAMP/)).toBeTruthy();
    expect(screen.getByRole<HTMLFieldSetElement>("group").disabled).toBe(true);
    expect(screen.getByText("Show the OpAMP client").getAttribute("href")).toBe("#/settings");
  });

  it("locks the response mode and the self-metric groups", async () => {
    const group = { name: "api", default: false, enabled: true, help: "x" };
    stub({ "/self-metrics": { groups: [group] } });
    render(
      <ManagedSections.Provider value={["response_mode", "self_metrics"]}>
        <ResponseMode mode="async" onChange={() => undefined} />
        <SelfMetricsCard live={false} />
      </ManagedSections.Provider>,
    );
    await screen.findByText("api");
    const sets = screen.getAllByRole<HTMLFieldSetElement>("group").filter((f) => f.disabled);
    expect(sets).toHaveLength(2);
  });

  it("names the managed sections on the cluster settings", async () => {
    stub({
      "/cluster/settings": {
        cluster: { version: 1, settings: {} },
        instances: [],
        editor: true,
        traffic_editor: true,
      },
      "/cluster/settings/changes?limit=20": [],
    });
    render(
      <ManagedSections.Provider value={["sampling", "limits"]}>
        <ClusterSettings live={false} every={5000} />
      </ManagedSections.Provider>,
    );
    expect(await screen.findByText(/Managed by OpAMP: sampling, limits/)).toBeTruthy();
  });
});

describe("OpAMPClientCard", () => {
  const client = {
    enabled: true,
    connected: true,
    endpoint: "wss://opamp.example/v1/opamp",
    instance_uid: "0193",
    config_status: "unset",
    managed: [],
    sections: ["limits"],
    applied: 0,
    failed: 0,
    connection_failures: 0,
  };

  it("is not there when the client is off", async () => {
    stub({ "/opamp/client": { ...client, enabled: false } });
    const { container } = render(<OpAMPClientCard live={false} />);
    await Promise.resolve();
    expect(container.textContent).toBe("");
  });

  it("shows the server and that no config came", async () => {
    stub({ "/opamp/client": client });
    render(<OpAMPClientCard live={false} />);
    expect(await screen.findByText("connected")).toBeTruthy();
    expect(screen.getByText(/none yet/)).toBeTruthy();
    expect(screen.getByText("wss://opamp.example/v1/opamp")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /help|about|OpAMP/i }));
  });

  it("shows a failed config and a lost connection", async () => {
    stub({
      "/opamp/client": {
        ...client,
        connected: false,
        error: "connection refused",
        config_status: "failed",
        config_error: "bad OTTL",
        config_time: new Date().toISOString(),
        managed: ["limits", "processors"],
      },
    });
    render(<OpAMPClientCard live={false} />);
    expect(await screen.findByText("not connected")).toBeTruthy();
    expect(screen.getByText(/nothing changed: bad OTTL/)).toBeTruthy();
    expect(screen.getByText(/connection refused/)).toBeTruthy();
    expect(screen.getByText("limits, processors")).toBeTruthy();
  });
});
