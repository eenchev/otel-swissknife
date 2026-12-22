import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { DesiredView } from "../lib/clusterTypes";
import { ClusterSettings, Editor } from "./clusterSettings";

const now = new Date().toISOString();

function view(editor: boolean): DesiredView {
  return {
    role: "ingestor",
    cluster: {
      version: 2,
      revision: "8117cfab0434defd499420fa39cba0e2",
      scope: "cluster",
      actor: "basic:ann",
      updated: now,
      settings: { response_mode: "async" },
    },
    overrides: { "ing-b": 1 },
    instances: [
      {
        instance: "ing-a",
        health: "up",
        state: "applied",
        want_revision: "8117cfab0434defd499420fa39cba0e2",
        want_cluster_version: 2,
        want_instance_version: 0,
        applied: {
          revision: "8117cfab0434defd499420fa39cba0e2",
          cluster_version: 2,
          instance_version: 0,
        },
      },
      {
        instance: "ing-b",
        health: "up",
        state: "rejected",
        want_revision: "aa11bb22cc33dd44aa11bb22cc33dd44",
        want_cluster_version: 2,
        want_instance_version: 1,
        applied: { revision: "none", cluster_version: 2, instance_version: 0 },
        error: 'destinations: "x" is not a destination',
      },
    ],
    editor,
    traffic_editor: false,
  };
}

function stub(editor: boolean): { url: string; init?: RequestInit }[] {
  const calls: { url: string; init?: RequestInit }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init?: RequestInit) => {
      calls.push({ url, init });
      let body: unknown = view(editor);
      if (url.includes("/changes")) {
        body = [
          {
            id: "1",
            scope: "cluster",
            version: 2,
            revision: "8117cfab0434defd499420fa39cba0e2",
            actor: "basic:ann",
            time: now,
            fields: ["response_mode"],
            affected: ["ing-a"],
          },
        ];
      } else if (url.includes("/cluster/settings/")) {
        body = { version: 1, scope: "instance", instance: "ing-a", settings: {} };
      }
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
    }),
  );
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

test("shows the state of each ingestor and the changes", async () => {
  stub(false);
  render(<ClusterSettings live every={10_000} />);
  expect(await screen.findByText("rejected")).toBeTruthy();
  expect(screen.getByText("applied")).toBeTruthy();
  expect(screen.getByText(/is not a destination/)).toBeTruthy();
  expect(await screen.findByText(/response_mode$/)).toBeTruthy();
  // Each ingestor shows the revision that it runs, and the wanted one when
  // it differs.
  expect(screen.getAllByText("ing-a", { selector: "td" })[0]?.closest("tr")?.textContent).toBe(
    "ing-aapplied8117cfab",
  );
  expect(screen.getAllByText("ing-b", { selector: "td" })[0]?.closest("tr")?.textContent).toContain(
    "config file only → aa11bb22",
  );
  expect(screen.getByText(/Read-only/)).toBeTruthy();
  expect(screen.queryByText("Publish")).toBeNull();
});

test("an editor publishes the next version", async () => {
  const calls = stub(true);
  render(<ClusterSettings live every={10_000} />);
  const boxes = await screen.findAllByLabelText("Settings as JSON");
  const first = boxes[0];
  if (!first) {
    throw new Error("no editor");
  }
  fireEvent.input(first, { target: { value: '{"response_mode":"primary"}' } });
  fireEvent.click(screen.getByText("Publish"));
  await waitFor(() => {
    const put = calls.find((c) => c.init?.method === "PUT");
    expect(put?.url).toContain("/api/v1/cluster/settings");
    expect(JSON.parse(put?.init?.body as string)).toEqual({
      version: 2,
      settings: { response_mode: "primary" },
    });
  });
});

test("an edit keeps the version that it started from", async () => {
  const calls = stub(true);
  const props = { path: "/cluster/settings/ing-a", canEdit: true, onDone: vi.fn() };
  const doc = { version: 2, scope: "instance", settings: {} };
  const { rerender } = render(<Editor {...props} doc={doc} />);
  fireEvent.input(screen.getByLabelText("Settings as JSON"), { target: { value: "{ }" } });
  rerender(<Editor {...props} doc={{ ...doc, version: 3 }} />); // someone published
  fireEvent.click(screen.getByText("Publish"));
  await waitFor(() => {
    expect(JSON.parse(calls[0]?.init?.body as string)).toEqual({ version: 2, settings: {} });
  });
});

test("an edit after a failed preflight needs a new one", async () => {
  const preflight = { id: "c1", hash: "h", passed: false, done: true, members: [] };
  const bodies: unknown[] = [];
  vi.stubGlobal("fetch", (_url: string, init?: RequestInit) => {
    bodies.push(JSON.parse(init?.body as string));
    return Promise.resolve(
      new Response(JSON.stringify({ error: "failed", preflight }), { status: 422 }),
    );
  });
  const doc = { version: 2, scope: "cluster", settings: {} };
  render(<Editor path="/cluster/settings" role="ingestor" canEdit doc={doc} onDone={vi.fn()} />);
  const box = screen.getByLabelText("Settings as JSON");
  fireEvent.input(box, { target: { value: "{ }" } });
  fireEvent.click(screen.getByText("Publish"));
  fireEvent.click(await screen.findByText("Publish anyway…"));
  fireEvent.click(screen.getByText("Publish anyway"));
  await waitFor(() => {
    expect(bodies[1]).toEqual({ version: 2, settings: {}, force: true, preflight: "c1" });
  });
  fireEvent.input(box, { target: { value: '{"response_mode":"async"}' } });
  expect(screen.queryByText(/anyway/)).toBeNull();
});

test("before the first publish, the config files apply", () => {
  const doc = { version: 0, revision: "none", scope: "cluster", settings: {} };
  const props = { path: "/cluster/settings", canEdit: false, doc, onDone: vi.fn() };
  const { rerender } = render(<Editor {...props} role="ingestor" />);
  expect(screen.getByText("Nothing is published: the config files apply.")).toBeTruthy();
  rerender(<Editor {...props} />); // the cluster-wide settings can still apply
  expect(screen.getByText("No overrides are published.")).toBeTruthy();
});
