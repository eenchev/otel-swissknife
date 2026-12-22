import { fireEvent, render, screen } from "@testing-library/preact";

import type { OpAMPAgent } from "../lib/opampTypes";
import type { Mark } from "../components/lintEditor";
import { applyBlock, remoteState, remoteText } from "./agentRemote";
import { Agents, caps, healthPill } from "./agents";

const dialog = vi.hoisted(() => ({ yes: true, asked: [] as string[] }));
vi.mock("../components/dialog", () => ({
  askConfirm: (o: { title: string }) => {
    dialog.asked.push(o.title);
    return Promise.resolve(dialog.yes);
  },
  askText: () => Promise.resolve(null),
  tell: () => Promise.resolve(),
}));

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

describe("Agents", () => {
  it("lists the agents, shows one and applies a config and a restart", async () => {
    dialog.yes = true;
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
    const apply = screen.getByText<HTMLButtonElement>("Apply");
    await vi.waitFor(() => {
      expect(apply.disabled).toBe(false);
    });
    fireEvent.click(apply);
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

  it("says that a restart is sent, and closes the detail with Back", async () => {
    dialog.yes = true;
    stub((url) => {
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
    const btn = await screen.findByText("Restart");
    expect(btn.closest(".head")).toBeTruthy();
    fireEvent.click(btn);
    expect(await screen.findByText(/Restart sent at/)).toBeTruthy();
    expect(screen.getByRole("region", { name: "Agent detail" }).className).toContain("open");
    fireEvent.click(screen.getByText(/Back to the list/));
    await vi.waitFor(() => {
      expect(screen.queryByRole("region", { name: "Agent detail" })).toBeNull();
    });
  });

  it("turns the actions off for an offline agent and shows a failed config", async () => {
    const off: OpAMPAgent = {
      ...agent,
      connected: false,
      remote_config: "a: 1",
      remote_config_status: { status: "failed", error: "bad exporter", current: true },
    };
    stub((url) => {
      if (url.endsWith("/opamp/agents")) {
        return { enabled: true, address: "[::]:4320", agents: [off] };
      }
      if (url.includes("/lint/")) {
        return { diagnostics: [] };
      }
      return off;
    });
    render(<Agents live={false} />);
    fireEvent.click(await screen.findByText("otelcol-contrib"));
    const restart = await screen.findByText<HTMLButtonElement>("Restart");
    expect(restart.disabled).toBe(true);
    expect(screen.getByText<HTMLButtonElement>("Apply").disabled).toBe(true);
    expect(screen.getByText(/did not apply the config: bad exporter/)).toBeTruthy();
    expect(screen.getAllByText(/The agent is offline/).length).toBe(2);
  });

  it("explains how to turn the server on", async () => {
    stub(() => ({ enabled: false, agents: [] }));
    render(<Agents live={false} />);
    expect(await screen.findByText(/The OpAMP server is off/)).toBeTruthy();
  });

  it("turns Apply off while the lint runs and while it has errors", () => {
    const err: Mark = { severity: "error", message: "x", line: 1, col: 1, end_col: 2 };
    const warn: Mark = { ...err, severity: "warning" };
    expect(applyBlock(agent, "a", { marks: [], of: null })).toBe("Checking the config…");
    expect(applyBlock(agent, "a", { marks: [], of: "b" })).toBe("Checking the config…");
    expect(applyBlock(agent, "a", { marks: [err, warn], of: "a" })).toContain(
      "Fix the lint errors",
    );
    expect(applyBlock(agent, "a", { marks: [warn], of: "a" })).toBeNull();
    expect(applyBlock({ ...agent, connected: false }, "a", { marks: [], of: "a" })).toContain(
      "offline",
    );
  });

  it("names the health and the remote config status", () => {
    expect(healthPill(agent)).toEqual(["ok", "healthy"]);
    expect(healthPill({ ...agent, connected: false })).toEqual(["disabled", "offline"]);
    expect(healthPill({ ...agent, health: undefined })).toEqual(["disabled", "no health data"]);
    expect(
      healthPill({
        ...agent,
        health: undefined,
        capabilities: [...agent.capabilities, "ReportsHealth"],
      }),
    ).toEqual(["idle", "no health yet"]);
    expect(caps(agent)).toEqual([
      ["cap config", "config"],
      ["cap warn", "restart"],
    ]);
    expect(caps({ ...agent, accepts_remote_config: false, accepts_restart: false })).toEqual([
      ["cap disabled", "reports"],
    ]);
    expect(remoteState(agent)).toBe("disabled");
    expect(
      remoteState({ ...agent, remote_config_status: { status: "failed", current: true } }),
    ).toBe("error");
    expect(
      remoteState({ ...agent, remote_config_status: { status: "applied", current: true } }),
    ).toBe("ok");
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

  it("sends sections, with no Collector lint, to another SwissKnife", async () => {
    const knife = { ...agent, name: "otel-swissknife", components: [] };
    const calls = stub((url) =>
      url.endsWith("/opamp/agents") ? { enabled: true, agents: [knife] } : knife,
    );
    render(<Agents live={false} />);
    const [row] = await screen.findAllByText("otel-swissknife");
    fireEvent.click(row ?? document.body);
    await screen.findByText(/sections of the otel-swissknife config file/);
    const editor = screen.getByRole<HTMLTextAreaElement>("textbox");
    expect(editor.value).toBe(""); // its effective config has sections that it refuses
    fireEvent.input(editor, { target: { value: "response_mode: async" } });
    const apply = screen.getByRole<HTMLButtonElement>("button", { name: "Apply" });
    await vi.waitFor(() => {
      expect(apply.disabled).toBe(false);
    });
    fireEvent.click(apply);
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "PUT")).toBe(true);
    });
    expect(calls.some((c) => c.url.includes("/lint/"))).toBe(false);
  });
});
