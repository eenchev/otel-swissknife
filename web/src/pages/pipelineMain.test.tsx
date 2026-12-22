import { render, screen, waitFor } from "@testing-library/preact";

import { ofIngestor, setMain, setPipelineIngestor } from "../lib/features";
import { Pipeline } from "./pipeline";

afterEach(() => {
  vi.unstubAllGlobals();
  setMain(false);
  setPipelineIngestor("");
});

describe("Pipeline on Main", () => {
  it("adds the selected ingestor to the paths on Main only", () => {
    setPipelineIngestor("ing-2");
    expect(ofIngestor("/receivers")).toBe("/receivers");
    setMain(true);
    expect(ofIngestor("/receivers")).toBe("/receivers?instance=ing-2");
  });

  it("selects the first ingestor, and nothing is read-only", async () => {
    setMain(true);
    const urls: string[] = [];
    vi.stubGlobal("fetch", (url: string) => {
      urls.push(url);
      const body = url.includes("/cluster/instances")
        ? { instances: [{ instance_id: "ing-1", role: "ingestor", health: "up" }], total: 1 }
        : url.includes("/destinations")
          ? { mode: "primary", destinations: [] }
          : url.includes("/receivers")
            ? { receivers: [] }
            : { processors: [], contexts: {} };
      return Promise.resolve(new Response(JSON.stringify(body)));
    });
    const { container } = render(<Pipeline stage="receivers" live={false} />);
    expect(await screen.findByText(/go to all ingestors/)).toBeTruthy();
    expect(screen.getAllByText("ing-1").length).toBeGreaterThan(0);
    expect(container.querySelector("fieldset[disabled]")).toBeNull();
    // A change names its ingestor.
    await waitFor(() => {
      expect(ofIngestor("/receivers")).toBe("/receivers?instance=ing-1");
      expect(urls.some((u) => u.endsWith("/receivers?instance=ing-1"))).toBe(true);
    });
  });
});
