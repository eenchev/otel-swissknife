import { fireEvent, render, screen } from "@testing-library/preact";

import { pick } from "../testPick";
import { type SelfTelemetry, SelfTelemetryCard, intervalError } from "./selfTelemetry";

const data: SelfTelemetry = {
  log_level: "info",
  logs_export: true,
  metrics_export: true,
  metrics_interval: "30s",
  log_format: "json",
  metrics_path: "/metrics",
  logs_otlp: { endpoint: "collector:4317", protocol: "grpc" },
  metrics_otlp: null,
};

function stub(answer = data): { url: string; init?: RequestInit }[] {
  const calls: { url: string; init?: RequestInit }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init?: RequestInit) => {
      calls.push({ url, init });
      return Promise.resolve(new Response(JSON.stringify(answer)));
    }),
  );
  return calls;
}

function puts(calls: { init?: RequestInit }[]): unknown[] {
  return calls
    .filter((c) => c.init?.method === "PUT")
    .map((c) => JSON.parse((c.init?.body as string | undefined) ?? "{}") as unknown);
}

describe("own logs and OTLP export", () => {
  it("checks the interval", () => {
    expect(intervalError("30s")).toBe("");
    expect(intervalError("1m30s")).toBe("");
    expect(intervalError("500ms")).toMatch(/1s to 1h/);
    expect(intervalError("2h")).toMatch(/1s to 1h/);
    expect(intervalError("soon")).toMatch(/duration/);
  });

  it("changes the level and the logs export at once; the targets are read-only", async () => {
    const calls = stub();
    render(<SelfTelemetryCard live={false} />);
    await screen.findByText("collector:4317");
    pick(screen.getByRole("combobox", { name: "Log level" }), "debug");
    pick(screen.getByRole("combobox", { name: "Console format" }), "text");
    const [logs, metrics] = screen.getAllByRole<HTMLInputElement>("switch");
    expect(metrics?.disabled).toBe(true);
    expect(screen.getByText("telemetry.metrics.otlp")).toBeTruthy();
    if (!logs) throw new Error("no box");
    fireEvent.click(logs);
    await vi.waitFor(() => {
      expect(puts(calls)).toEqual([
        { log_level: "debug" },
        { log_format: "text" },
        { logs_export: false },
      ]);
    });
    expect(screen.queryByRole("textbox", { name: /endpoint/i })).toBeNull();
    expect(screen.getByLabelText<HTMLInputElement>("Push interval").disabled).toBe(true);
  });

  it("sets a valid interval only", async () => {
    const calls = stub({
      ...data,
      metrics_otlp: { endpoint: "collector:4318", protocol: "http" },
    });
    render(<SelfTelemetryCard live={false} />);
    const input = await screen.findByLabelText<HTMLInputElement>("Push interval");
    await vi.waitFor(() => {
      expect(input.value).toBe("30s");
    });
    const btn = screen.getByRole<HTMLButtonElement>("button", { name: "Set interval" });
    expect(btn.disabled).toBe(true);
    fireEvent.input(input, { target: { value: "100ms" } });
    await vi.waitFor(() => {
      expect(input.getAttribute("aria-invalid")).toBe("true");
    });
    expect(btn.disabled).toBe(true);
    fireEvent.input(input, { target: { value: "10s" } });
    await vi.waitFor(() => {
      expect(btn.disabled).toBe(false);
    });
    fireEvent.click(btn);
    await vi.waitFor(() => {
      expect(puts(calls)).toEqual([{ metrics_interval: "10s" }]);
    });
  });
});
