import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { ConfigFile } from "../lib/types";
import { ConfigFileCard, Receivers } from "./settings";

function file(p: Partial<ConfigFile>): ConfigFile {
  return {
    path: "/etc/osk.yaml",
    writable: true,
    changed_on_disk: false,
    modified: true,
    autosave: false,
    diff: [
      { op: " ", text: "destinations:" },
      { op: "+", text: "  - name: mirror" },
    ],
    ...p,
  };
}

function mockFetch(responses: Record<string, { status?: number; body: unknown }>): string[] {
  const calls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? "GET"} ${url}`);
      const r = responses[url] ?? { status: 404, body: { error: "no" } };
      return Promise.resolve(new Response(JSON.stringify(r.body), { status: r.status ?? 200 }));
    }),
  );
  return calls;
}

describe("ConfigFileCard", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows unsaved changes and saves", async () => {
    const calls = mockFetch({
      "/api/v1/config/file": { body: file({}) },
      "/api/v1/config/save": { body: file({ modified: false }) },
    });
    render(<ConfigFileCard live={false} onReloaded={() => undefined} />);
    await screen.findByText("unsaved changes");
    fireEvent.click(screen.getByText(/Show changes \(1\)/));
    expect(screen.getByText(/name: mirror/).className).toBe("add");
    fireEvent.click(screen.getByText("Save to config file"));
    await screen.findByText(/Saved\./);
    expect(calls).toContain("POST /api/v1/config/save");
  });

  it("keeps the other file actions in the More menu", async () => {
    mockFetch({ "/api/v1/config/file": { body: file({}) } });
    render(<ConfigFileCard live={false} onReloaded={() => undefined} />);
    await screen.findByText("Save to config file");
    expect(screen.getAllByRole("button", { name: /Save|Show changes|More/ })).toHaveLength(3);
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    const a = screen.getByText("Download (secrets redacted)");
    expect(a.getAttribute("href")).toBe("/api/v1/config/file/download");
    expect(screen.getByText("Prometheus /metrics").getAttribute("target")).toBe("_blank");
    expect(screen.getByText("Discard (reload from file)")).toBeTruthy();
  });

  it("offers overwrite on a conflict", async () => {
    mockFetch({
      "/api/v1/config/file": { body: file({ changed_on_disk: true }) },
      "/api/v1/config/save": { status: 409, body: { error: "changed on disk" } },
    });
    render(<ConfigFileCard live={false} onReloaded={() => undefined} />);
    fireEvent.click(await screen.findByText("Save to config file"));
    await screen.findByText("Overwrite anyway");
  });

  it("disables Save for a read-only file", async () => {
    mockFetch({
      "/api/v1/config/file": { body: file({ writable: false, reason: "file is read-only" }) },
    });
    render(<ConfigFileCard live={false} onReloaded={() => undefined} />);
    await screen.findByText(/Save is not available: file is read-only/);
    await waitFor(() => {
      expect(screen.getByText("Save to config file").closest("button")?.disabled).toBe(true);
    });
  });

  it("turns autosave on", async () => {
    const calls = mockFetch({
      "/api/v1/config/file": { body: file({}) },
      "/api/v1/config/autosave": { body: file({ autosave: true, modified: false }) },
    });
    render(<ConfigFileCard live={false} onReloaded={() => undefined} />);
    fireEvent.click(await screen.findByLabelText(/autosave/));
    await waitFor(() => {
      expect(calls).toContain("PUT /api/v1/config/autosave");
    });
  });

  it("shows a failed autosave", async () => {
    mockFetch({
      "/api/v1/config/file": {
        body: file({ autosave: true, autosave_error: "the config file changed on disk" }),
      },
    });
    render(<ConfigFileCard live={false} onReloaded={() => undefined} />);
    await screen.findByText(/The last autosave failed: the config file changed on disk/);
  });
});

describe("Settings", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("sends the stream limit of the Arrow receiver", async () => {
    const bodies: Record<string, unknown>[] = [];
    const receivers = {
      receivers: [
        {
          kind: "arrow",
          config: { listen: "0.0.0.0:4319", max_request_mib: 16, max_streams: 32 },
          running: true,
          address: "[::]:4319",
        },
      ],
    };
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        if (init?.method === "PUT") {
          bodies.push(JSON.parse(init.body as string) as Record<string, unknown>);
        }
        const body = url.endsWith("/receivers")
          ? receivers
          : url.endsWith("/config/file")
            ? file({ modified: false, diff: [] })
            : { enabled: false, agents: [] };
        return Promise.resolve(new Response(JSON.stringify(body)));
      }),
    );
    render(<Receivers live={false} />);
    // The card shows a summary; Edit opens the form.
    expect(await screen.findByText("32")).toBeTruthy();
    fireEvent.click(screen.getByText("Edit"));
    const input = await screen.findByDisplayValue("32");
    fireEvent.input(input, { target: { value: "8" } });
    fireEvent.click(screen.getByText("Apply"));
    await waitFor(() => {
      expect(bodies[0]).toMatchObject({ max_streams: 8, max_request_mib: 16 });
    });
  });
});
