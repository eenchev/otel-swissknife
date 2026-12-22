import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { DesiredView } from "../lib/clusterTypes";
import { ClusterSettings, Editor, versionText } from "./clusterSettings";

const now = new Date().toISOString();

function view(editor: boolean): DesiredView {
  return {
    role: "ingestor",
    cluster: {
      version: 2,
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
        want_cluster_version: 2,
        want_instance_version: 0,
        applied: { cluster_version: 2, instance_version: 0 },
      },
      {
        instance: "ing-b",
        health: "up",
        state: "rejected",
        want_cluster_version: 2,
        want_instance_version: 1,
        applied: { cluster_version: 2, instance_version: 0 },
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
  expect(screen.getByText(/Read-only/)).toBeTruthy();
  expect(screen.queryByText(/Publish version/)).toBeNull();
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
  fireEvent.click(screen.getByText("Publish version 3"));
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
  fireEvent.click(screen.getByText("Publish version 3"));
  await waitFor(() => {
    expect(JSON.parse(calls[0]?.init?.body as string)).toEqual({ version: 2, settings: {} });
  });
});

test("an edit after a failed preflight needs a new one", async () => {
  const preflight = { id: "c1", hash: "h", passed: false, done: true, members: [] };
  vi.stubGlobal("fetch", () =>
    Promise.resolve(new Response(JSON.stringify({ error: "failed", preflight }), { status: 422 })),
  );
  const doc = { version: 2, scope: "cluster", settings: {} };
  render(<Editor path="/cluster/settings" role="ingestor" canEdit doc={doc} onDone={vi.fn()} />);
  const box = screen.getByLabelText("Settings as JSON");
  fireEvent.input(box, { target: { value: "{ }" } });
  fireEvent.click(screen.getByText("Publish version 3"));
  fireEvent.click(await screen.findByText("Publish anyway…"));
  fireEvent.click(screen.getByText("Publish anyway"));
  expect(screen.getByText("Publish version 3 anyway")).toBeTruthy();
  fireEvent.input(box, { target: { value: '{"response_mode":"async"}' } });
  expect(screen.queryByText(/anyway/)).toBeNull();
});

test("versionText", () => {
  expect(
    versionText({
      instance: "a",
      health: "up",
      state: "pending",
      want_cluster_version: 3,
      want_instance_version: 1,
      applied: { cluster_version: 2, instance_version: 1 },
    }),
  ).toBe("3.1 (applied 2.1)");
});
