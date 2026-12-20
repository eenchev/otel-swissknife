import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetTargets } from "../components/collectorTarget";
import type { CollectorConfig } from "../lib/colgenTypes";
import { pick } from "../testPick";
import { CollectorConfigPage } from "./collectorConfig";

const answer: CollectorConfig = {
  yaml: "receivers:\n  otlp: {}\n",
  notes: ['Destination "x": fault injection. The Collector has no equivalent.'],
  diagnostics: [{ severity: "warning", message: "unused", line: 2, col: 3, end_col: 7 }],
};

const lintAnswer = {
  diagnostics: [{ severity: "error", message: "bad", line: 1, col: 1, end_col: 7 }],
};

const targets = {
  distributions: [
    { name: "otelcol", versions: ["0.167.0", "0.166.0"] },
    { name: "otelcol-contrib", versions: ["0.167.0"] },
  ],
};

const targetAnswer = {
  diagnostics: [{ severity: "error", message: "not in otelcol", line: 2, col: 3, end_col: 7 }],
};

let canValidate = false;

function answerFor(url: string, init: RequestInit | undefined, body: unknown): unknown {
  if (url.endsWith("/lint/collector/targets")) {
    return canValidate
      ? {
          ...targets,
          validate: true,
          validator: {
            path: "/usr/bin/otelcol-contrib",
            command: "otelcol-contrib",
            version: "0.167.0",
          },
        }
      : targets;
  }
  if (url.endsWith("/lint/collector")) {
    return typeof init?.body === "string" && init.body.includes('"target"')
      ? targetAnswer
      : lintAnswer;
  }
  return body;
}

type Fetch = (url: string, init?: RequestInit) => Promise<Response>;

// lintBody is the body of the last lint request.
function lintBody(fetch: ReturnType<typeof vi.fn<Fetch>>): string {
  const last = fetch.mock.calls.filter(([u]) => u.endsWith("/lint/collector")).at(-1);
  const b = last?.[1]?.body;
  return typeof b === "string" ? b : "";
}

function stub(body: unknown, status = 200): ReturnType<typeof vi.fn<Fetch>> {
  const fetch = vi.fn<Fetch>((url, init) =>
    Promise.resolve(new Response(JSON.stringify(answerFor(url, init, body)), { status })),
  );
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

afterEach(() => {
  canValidate = false;
  resetTargets();
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});

describe("CollectorConfigPage", () => {
  it("shows the config and the findings, with the notes only in the YAML", async () => {
    stub(answer);
    render(<CollectorConfigPage />);
    const editor = await screen.findByLabelText<HTMLTextAreaElement>("Collector config");
    expect(editor.value).toBe(answer.yaml);
    expect(screen.queryByText(/fault injection/)).toBeNull(); // only in the YAML
    screen.getByText("0 errors, 1 warning.");
    expect(screen.queryByText("Download")).toBeNull();
    fireEvent.input(editor, { target: { value: "edited: true\n" } });
    await screen.findByText("1 error, 0 warnings.");
    fireEvent.click(screen.getByText("Regenerate"));
    await waitFor(() => {
      expect(editor.value).toBe(answer.yaml);
    });
  });
  it("copies the text", async () => {
    stub(answer);
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    render(<CollectorConfigPage />);
    fireEvent.click(await screen.findByText("Copy"));
    await screen.findByText("Copied");
    expect(writeText).toHaveBeenCalledWith(answer.yaml);
  });
  it("checks the config for a chosen release and keeps the choice", async () => {
    const fetch = stub(answer);
    const { unmount } = render(<CollectorConfigPage />);
    const dist = await screen.findByLabelText("Collector distribution");
    expect(screen.queryByLabelText("Collector version")).toBeNull();
    pick(dist, "otelcol");
    await screen.findByText("1 error, 0 warnings.");
    expect(lintBody(fetch)).toContain('"version":"0.167.0"');
    pick(screen.getByLabelText("Collector version"), "0.166.0");
    await waitFor(() => {
      expect(lintBody(fetch)).toContain('"version":"0.166.0"');
    });
    unmount();
    render(<CollectorConfigPage />);
    expect((await screen.findByLabelText("Collector version")).textContent).toContain("0.166.0");
    pick(screen.getByLabelText("Collector distribution"), "");
    await screen.findByText("0 errors, 1 warning.");
    expect(localStorage.getItem("osk-collector-target")).toBeNull();
  });
  it("hides Validate with otelcol when the proxy has no Collector binary", async () => {
    stub(answer);
    render(<CollectorConfigPage />);
    await screen.findByLabelText("Collector distribution");
    expect(screen.queryByLabelText("Validate with otelcol")).toBeNull();
  });
  it("also runs otelcol validate when chosen and keeps the choice", async () => {
    canValidate = true;
    const fetch = stub(answer);
    const { unmount } = render(<CollectorConfigPage />);
    const box = await screen.findByLabelText<HTMLInputElement>("Validate with otelcol");
    expect(box.checked).toBe(false);
    screen.getByText("/usr/bin/otelcol-contrib");
    screen.getByText(/runs otelcol-contrib 0\.167\.0/);
    expect(screen.queryByRole("textbox", { name: /otelcol/i })).toBeNull(); // read only
    fireEvent.click(box);
    await screen.findByText("1 error, 0 warnings.");
    expect(lintBody(fetch)).toContain('"validate":true');
    unmount();
    render(<CollectorConfigPage />);
    const again = await screen.findByLabelText<HTMLInputElement>("Validate with otelcol");
    expect(again.checked).toBe(true);
    fireEvent.click(again);
    await screen.findByText("0 errors, 1 warning.");
    expect(localStorage.getItem("osk-otelcol-validate")).toBeNull();
  });
  it("shows an error", async () => {
    stub({ error: "boom" }, 500);
    render(<CollectorConfigPage />);
    await screen.findByText("boom");
  });
});
