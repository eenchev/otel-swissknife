import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { CollectorConfig } from "../lib/colgenTypes";
import { CollectorConfigPage } from "./collectorConfig";

const answer: CollectorConfig = {
  yaml: "receivers:\n  otlp: {}\n",
  notes: ['Destination "x": fault injection. The Collector has no equivalent.'],
  diagnostics: [{ severity: "warning", message: "unused", line: 2, col: 3, end_col: 7 }],
};

const lintAnswer = {
  diagnostics: [{ severity: "error", message: "bad", line: 1, col: 1, end_col: 7 }],
};

function stub(body: unknown, status = 200): void {
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve(
        new Response(JSON.stringify(url.endsWith("/lint/collector") ? lintAnswer : body), {
          status,
        }),
      ),
    ),
  );
}

afterEach(() => {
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
  it("shows an error", async () => {
    stub({ error: "boom" }, 500);
    render(<CollectorConfigPage />);
    await screen.findByText("boom");
  });
});
