import { fireEvent, render, screen } from "@testing-library/preact";

import type { OpAMPAgent } from "../lib/opampTypes";
import { Agents, OpAMPCard, healthPill, remoteText } from "./agents";

const agent: OpAMPAgent = {
  id: "01930000-0000-0000-0000-000000000042",
  name: "otelcol-contrib",
  version: "0.140.0",
  host: "node-1",
  os: "linux",
  identifying_attributes: [{ key: "service.name", value: "otelcol-contrib" }],
  non_identifying_attributes: [{ key: "host.name", value: "node-1" }],
  capabilities: ["ReportsStatus", "AcceptsRemoteConfig", "AcceptsRestartCommand"],
  accepts_remote_config: true,
  accepts_restart: true,
  transport: "websocket",
  remote_address: "10.0.0.1:5000",
  connected: true,
  connected_at: new Date().toISOString(),
  last_seen: new Date().toISOString(),
  messages: 12,
  health: { healthy: true, status: "StatusOK", start_time: new Date().toISOString() },
  components: [
    {
      name: "pipeline:traces/exporter:otlp",
      healthy: false,
      status: "StatusRecoverableError",
      last_error: "connection refused",
    },
  ],
  restart_pending: false,
  effective_config: [{ name: "", content_type: "text/yaml", body: "exporters:\n  debug: {}\n" }],
};

function stub(
  answers: (url: string, init?: RequestInit) => unknown,
): { url: string; init?: RequestInit }[] {
  const calls: { url: string; init?: RequestInit }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init?: RequestInit) => {
      calls.push({ url, init });
      return Promise.resolve(new Response(JSON.stringify(answers(url, init))));
    }),
  );
  return calls;
}

describe("OpAMPCard", () => {
  it("shows the server and the connected agents", async () => {
    stub(() => ({ enabled: true, address: "[::]:4320", agents: [agent] }));
    render(<OpAMPCard live={false} />);
    expect(await screen.findByText("listening on [::]:4320")).toBeTruthy();
    expect(screen.getByText(/1 agents connected/)).toBeTruthy();
  });

  it("tells how to turn it on", async () => {
    stub(() => ({ enabled: false, agents: [] }));
    render(<OpAMPCard live={false} />);
    expect(await screen.findByText("off")).toBeTruthy();
  });
});

describe("Agents", () => {
  it("lists the agents, shows one and applies a config and a restart", async () => {
    vi.stubGlobal("confirm", () => true);
    const calls = stub((url) => {
      if (url.endsWith("/opamp/agents")) {
        return { enabled: true, address: "[::]:4320", agents: [agent] };
      }
      if (url.includes("/lint/")) {
        return { diagnostics: [] };
      }
      return agent;
    });
    render(<Agents live={false} />);
    fireEvent.click(await screen.findByText("otelcol-contrib"));
    await screen.findByText("pipeline:traces/exporter:otlp");
    expect(screen.getByText(/1 components, 1 with an error/)).toBeTruthy();
    expect(screen.getByLabelText("Effective config").textContent).toContain("debug");
    expect(screen.getByText(/1 connected/)).toBeTruthy();
    fireEvent.click(screen.getByText("Apply"));
    fireEvent.click(screen.getByText("Restart"));
    await vi.waitFor(() => {
      expect(calls.some((c) => c.url.endsWith("/restart") && c.init?.method === "POST")).toBe(true);
    });
    const put = calls.find((c) => c.init?.method === "PUT");
    expect(put?.url).toContain("/config");
    expect(JSON.parse((put?.init?.body as string | undefined) ?? "{}")).toEqual({
      config: "exporters:\n  debug: {}\n",
    });
  });

  it("explains how to turn the server on", async () => {
    stub(() => ({ enabled: false, agents: [] }));
    render(<Agents live={false} />);
    expect(await screen.findByText(/The OpAMP server is off/)).toBeTruthy();
  });

  it("names the health and the remote config status", () => {
    expect(healthPill(agent)).toEqual(["ok", "healthy"]);
    expect(healthPill({ ...agent, connected: false })).toEqual(["disabled", "offline"]);
    expect(healthPill({ ...agent, health: undefined })).toEqual(["idle", "no health"]);
    expect(healthPill({ ...agent, health: { healthy: false, status: "x" } })).toEqual([
      "error",
      "unhealthy",
    ]);
    expect(remoteText(agent)).toBe("none sent");
    expect(remoteText({ ...agent, remote_config: "a: 1" })).toBe("sent, no status yet");
    expect(
      remoteText({ ...agent, remote_config_status: { status: "unset", current: false } }),
    ).toBe("none sent");
    expect(
      remoteText({
        ...agent,
        remote_config: "a: 1",
        remote_config_status: { status: "failed", error: "bad", current: false },
      }),
    ).toBe("failed (of an older config): bad");
  });
});
