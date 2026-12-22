import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import { setMain } from "../lib/features";
import { pick } from "../testPick";
import { OwnSettings, processLabel } from "./ownSettings";

const telemetry = (level: string): unknown => ({
  log_level: level,
  log_format: "text",
  logs_export: true,
  metrics_export: true,
  metrics_interval: "30s",
});

afterEach(() => {
  vi.unstubAllGlobals();
  setMain(false);
});

function stub(): string[] {
  const calls: string[] = [];
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
    const put = init?.method === "PUT";
    if (put) {
      calls.push(`${url} ${typeof init.body === "string" ? init.body : ""}`);
    }
    let body: unknown = { groups: [] };
    if (url.includes("/cluster/instances")) {
      body = {
        instances: [
          { instance_id: "main-1", role: "main", health: "up" },
          { instance_id: "an-1", role: "analyzer", health: "up" },
        ],
      };
    } else if (url.includes("/cluster/analyzer-settings")) {
      body = { instances: [{ instance: "an-1", state: "pending", want_instance_version: 1 }] };
    } else if (url.includes("/self-telemetry")) {
      body = telemetry(put ? "debug" : "info");
    }
    return Promise.resolve(new Response(JSON.stringify(body)));
  });
  return calls;
}

describe("OwnSettings", () => {
  it("names the role only when the id does not", () => {
    expect(processLabel({ instance_id: "analyzer-1", role: "analyzer" })).toBe("analyzer-1");
    expect(processLabel({ instance_id: "eu-1", role: "ingestor" })).toBe("eu-1 (ingestor)");
  });

  it("changes the settings of the selected process on Main", async () => {
    setMain(true);
    const calls = stub();
    render(<OwnSettings live={false} />);
    await screen.findByLabelText("Log level");
    fireEvent.click(screen.getByLabelText("Process"));
    fireEvent.click(await screen.findByRole("option", { name: "an-1 (analyzer)" }));
    // The settings of the last process stay, inert, until the new ones are there.
    expect(screen.getAllByLabelText("Log level")[0]?.closest("[inert]")).not.toBeNull();
    await waitFor(() => {
      expect(document.querySelector("[inert]")).toBeNull();
    });
    pick(await screen.findByLabelText("Log level"), "debug");
    await screen.findByText(/did not apply the last change yet/);
    expect(calls).toEqual(['/api/v1/self-telemetry?instance=an-1 {"log_level":"debug"}']);
    // The analyzer still runs the old level: the page shows the wanted one.
    expect(screen.getByLabelText("Log level").textContent).toContain("debug");
  });

  it("has no process list outside Main", async () => {
    const calls = stub();
    render(<OwnSettings live={false} />);
    pick(await screen.findByLabelText("Log level"), "debug");
    await waitFor(() => {
      expect(calls).toEqual(['/api/v1/self-telemetry {"log_level":"debug"}']);
    });
    expect(screen.queryByLabelText("Process")).toBeNull();
  });
});
