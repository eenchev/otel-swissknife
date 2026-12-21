import { render, screen } from "@testing-library/preact";

import type { DesiredView } from "../lib/clusterTypes";
import { PublishState, publishField, staleText } from "./clusterPublish";

const view: DesiredView = {
  cluster: { version: 3, scope: "cluster", settings: { response_mode: "async" } },
  overrides: {},
  ingestors: [
    {
      instance: "ing-a",
      health: "up",
      state: "applied",
      want_cluster_version: 3,
      want_instance_version: 0,
    },
    {
      instance: "ing-b",
      health: "up",
      state: "rejected",
      want_cluster_version: 3,
      want_instance_version: 0,
      error: "unknown function",
    },
  ],
  editor: true,
  traffic_editor: false,
};

describe("publish on Main", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("keeps the other fields and the loaded version", async () => {
    const bodies: unknown[] = [];
    vi.stubGlobal("fetch", (_url: string, init?: RequestInit) => {
      bodies.push(JSON.parse(init?.body as string));
      return Promise.resolve(
        new Response(JSON.stringify({ version: 4, scope: "cluster", settings: {} })),
      );
    });
    const v = await publishField(
      { version: 3, settings: { response_mode: "async" } },
      "processors",
      [],
    );
    expect(v).toBe(4);
    expect(bodies[0]).toEqual({ version: 3, settings: { response_mode: "async", processors: [] } });
  });

  it("returns null on a stale version", async () => {
    vi.stubGlobal("fetch", () =>
      Promise.resolve(new Response(JSON.stringify({ error: "stale" }), { status: 409 })),
    );
    expect(await publishField({ version: 1, settings: {} }, "sampling", {})).toBeNull();
    expect(staleText).toMatch(/apply your change again/);
  });

  it("says when only part of the cluster applied it", async () => {
    vi.stubGlobal("fetch", () => Promise.resolve(new Response(JSON.stringify(view))));
    render(<PublishState version={3} />);
    expect(
      await screen.findByText("Published version 3: applied on 1 of 2 ingestors, rejected on 1."),
    ).toBeTruthy();
    expect(screen.getByText("unknown function")).toBeTruthy();
  });
});
