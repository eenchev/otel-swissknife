import { render, screen } from "@testing-library/preact";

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

  it("shows the pipeline of an ingestor, read-only", async () => {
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
    const { container } = render(<Pipeline stage="destinations" live={false} />);
    expect(await screen.findByText(/Read-only/)).toBeTruthy();
    expect(screen.getAllByText("ing-1").length).toBeGreaterThan(0);
    expect(container.querySelector("fieldset.plain")?.hasAttribute("disabled")).toBe(true);
    expect(urls.some((u) => u.includes("/destinations"))).toBe(true);
  });
});
