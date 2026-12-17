import { fireEvent, render, screen } from "@testing-library/preact";

import { ExportBundle, ImportBundle, importedText } from "./bundle";

function pick(content: string): void {
  const input = document.querySelector<HTMLInputElement>("input[type=file]");
  if (!input) {
    throw new Error("no file input");
  }
  const file = new File([content], "bundle.json", { type: "application/json" });
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  fireEvent.change(input);
}

const answer = (signal: string) => ({
  capture: { id: "abc", signal },
  stats: { items: 3, errors: 1, requests: 2 },
});

describe("bundles", () => {
  it("links the export", () => {
    render(<ExportBundle id="tail-traces" />);
    expect(screen.getByText("Export bundle").getAttribute("href")).toBe(
      "/api/v1/captures/tail-traces/bundle?download=1",
    );
  });

  it("tells where an import comes from", () => {
    const t = importedText({
      bundled: "2026-12-17T10:00:00Z",
      from: "0.0.3",
      redacted: true,
      masked: 4,
    });
    expect(t).toContain("otel-swissknife 0.0.3");
    expect(t).toContain("4 values masked");
    expect(importedText({ bundled: "2026-12-17T10:00:00Z", redacted: false, masked: 0 })).toContain(
      "not redacted",
    );
  });

  it("imports a bundle of this signal", async () => {
    const bodies: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) => {
        bodies.push(init?.body as string);
        return Promise.resolve(new Response(JSON.stringify(answer("traces"))));
      }),
    );
    const got: string[] = [];
    render(<ImportBundle signal="traces" onImported={(id) => got.push(id)} />);
    pick('{"format":"otel-swissknife-bundle"}');
    await screen.findByText(/Imported 3 items \(1 errors, 2 requests\)/);
    expect(got).toEqual(["abc"]);
    expect(JSON.parse(bodies[0] ?? "{}")).toEqual({ format: "otel-swissknife-bundle" });
  });

  it("opens the page of another signal", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(answer("logs"))))),
    );
    render(<ImportBundle signal="traces" onImported={() => undefined} />);
    pick("{}");
    await screen.findByText(/Imported 3 items/);
    expect(location.hash).toBe("#/logs?capture=abc");
  });

  it("shows an error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(new Response(JSON.stringify({ error: "not a bundle" }), { status: 400 })),
      ),
    );
    render(<ImportBundle signal="traces" onImported={() => undefined} />);
    pick("{}");
    expect(await screen.findByText(/not a bundle/)).toBeTruthy();
    pick("no json");
    expect(await screen.findByText(/JSON/)).toBeTruthy();
  });
});
