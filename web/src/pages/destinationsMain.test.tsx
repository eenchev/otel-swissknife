import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import { setMain, setPipelineIngestor } from "../lib/features";
import type { DestStatus } from "../lib/types";
import { Actions, Destinations } from "./destinations";

beforeEach(() => {
  setMain(true);
  setPipelineIngestor("ing-1");
});

afterEach(() => {
  vi.unstubAllGlobals();
  setMain(false);
  setPipelineIngestor("");
});

function dest(type?: string): DestStatus {
  return {
    config: { name: "sink", type, signals: ["traces"], queue: { size: 1 }, retry: {}, topics: {} },
    health: "idle",
    counters: {},
  } as unknown as DestStatus;
}

describe("destinations on Main", () => {
  it("offers Remove only for a black hole", () => {
    const noop = (): void => undefined;
    const props = { run: noop, onEdit: noop, onTest: noop, onBatches: noop };
    const r = render(<Actions d={dest()} {...props} />);
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.getByText("Disable")).toBeTruthy();
    expect(screen.queryByText("Remove")).toBeNull();
    r.unmount();
    render(<Actions d={dest("blackhole")} {...props} />);
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.getByText("Remove")).toBeTruthy();
  });

  it("sends a change to the selected ingestor and shows its state", async () => {
    const calls: string[] = [];
    let state = "applied";
    vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      if (method !== "GET") {
        calls.push(`${method} ${url}`);
        state = "rejected";
      }
      const body = url.includes("/cluster/settings")
        ? {
            cluster: { version: 0, settings: {} },
            instances: [
              {
                instance: "ing-1",
                state,
                error: state === "rejected" ? "no such thing" : undefined,
                want_revision: "none",
                want_cluster_version: 0,
                want_instance_version: 1,
              },
            ],
          }
        : url.includes("/destinations")
          ? { mode: "primary", destinations: [dest("blackhole")] }
          : {};
      return Promise.resolve(new Response(JSON.stringify(body)));
    });
    render(<Destinations live={false} />);
    expect(await screen.findByText(/uses the changes from Main/)).toBeTruthy();
    fireEvent.click(screen.getByLabelText("More actions"));
    fireEvent.click(screen.getByText("Disable"));
    expect(await screen.findByText("no such thing")).toBeTruthy();
    fireEvent.click(screen.getByText("Add black hole"));
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => {
      expect(calls).toEqual([
        "POST /api/v1/destinations/sink/disable?instance=ing-1",
        "POST /api/v1/destinations?instance=ing-1",
      ]);
    });
  });

  it("opens a new form for another destination", async () => {
    const two = [dest("blackhole"), dest("blackhole")];
    two[1] = {
      ...two[0],
      config: { ...two[0]?.config, name: "other", timeout: "7s" },
    } as DestStatus;
    vi.stubGlobal("fetch", () =>
      Promise.resolve(new Response(JSON.stringify({ mode: "primary", destinations: two }))),
    );
    render(<Destinations live={false} />);
    const [first, second] = await screen.findAllByRole("button", { name: "Edit" });
    fireEvent.click(first ?? document.body);
    expect(screen.queryByDisplayValue("7s")).toBeNull();
    fireEvent.click(second ?? document.body);
    expect(await screen.findByDisplayValue("7s")).toBeTruthy();
  });
});
