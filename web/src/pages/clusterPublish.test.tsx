import { fireEvent, render, screen } from "@testing-library/preact";

import type { DesiredView } from "../lib/clusterTypes";
import { PreflightFailed, PublishState, publishSettings, staleText } from "./clusterPublish";

const view: DesiredView = {
  role: "ingestor",
  cluster: { version: 3, scope: "cluster", settings: { response_mode: "async" } },
  overrides: {},
  instances: [
    {
      instance: "ing-a",
      health: "up",
      state: "applied",
      want_revision: "8117cfab0434",
      want_cluster_version: 3,
      want_instance_version: 0,
    },
    {
      instance: "ing-b",
      health: "up",
      state: "rejected",
      want_revision: "8117cfab0434",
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
        new Response(
          JSON.stringify({ version: 4, revision: "8117cfab0434", scope: "cluster", settings: {} }),
        ),
      );
    });
    const base = { version: 3, settings: { response_mode: "async" } };
    const v = await publishSettings(base, { ...base.settings, processors: [] });
    expect(v).toEqual({ kind: "ok", revision: "8117cfab0434" });
    expect(bodies[0]).toEqual({ version: 3, settings: { response_mode: "async", processors: [] } });
    const pf = { id: "c1", hash: "h", passed: false, done: true, members: [] };
    await publishSettings(base, {}, pf);
    expect(bodies[1]).toEqual({ version: 3, settings: {}, force: true, preflight: "c1" });
  });

  it("returns null on a stale version", async () => {
    vi.stubGlobal("fetch", () =>
      Promise.resolve(new Response(JSON.stringify({ error: "stale" }), { status: 409 })),
    );
    expect(await publishSettings({ version: 1, settings: {} }, {})).toEqual({ kind: "stale" });
    expect(staleText).toMatch(/apply your change again/);
  });

  it("returns a failed preflight and asks before it publishes anyway", async () => {
    const preflight = {
      id: "c1",
      hash: "h",
      passed: false,
      done: true,
      members: [
        { instance_id: "ing-a", boot_id: "b1", state: "ok" as const, app_version: "1.0" },
        {
          instance_id: "ing-b",
          boot_id: "b1",
          state: "rejected" as const,
          error: "no answer mode",
        },
        { instance_id: "ing-c", boot_id: "b1", state: "timed_out" as const },
      ],
      offline: ["ing-d"],
      disabled: ["ing-e"],
    };
    vi.stubGlobal("fetch", () =>
      Promise.resolve(
        new Response(JSON.stringify({ error: "the preflight failed", preflight }), { status: 422 }),
      ),
    );
    const res = await publishSettings({ version: 1, settings: {} }, {});
    expect(res.kind).toBe("preflight");
    const force = vi.fn();
    render(<PreflightFailed text="the preflight failed" preflight={preflight} force={force} />);
    expect(screen.getByText(/rejected it: no answer mode/)).toBeTruthy();
    expect(screen.getByText(/did not answer in time/)).toBeTruthy();
    expect(screen.getByText(/is offline: not checked/)).toBeTruthy();
    expect(screen.getByText(/uses only its config file: not checked/)).toBeTruthy();
    fireEvent.click(screen.getByText("Publish anyway…"));
    expect(force).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText("Publish anyway"));
    expect(force).toHaveBeenCalledTimes(1);
  });

  it("says when only part of the cluster applied it", async () => {
    const off = {
      instance: "ing-c",
      health: "up",
      state: "disabled",
      want_revision: "8117cfab0434",
      want_cluster_version: 3,
      want_instance_version: 0,
    };
    const all = { ...view, instances: [...(view.instances ?? []), off] };
    vi.stubGlobal("fetch", () => Promise.resolve(new Response(JSON.stringify(all))));
    render(<PublishState revision="8117cfab0434" />);
    expect(
      await screen.findByText(
        "Published revision 8117cfab: applied on 1 of 2 ingestors, rejected on 1.",
      ),
    ).toBeTruthy();
    expect(screen.getByText("unknown function")).toBeTruthy();
    expect(screen.getByText("Uses only its config file.")).toBeTruthy();
  });
});
