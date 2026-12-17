import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { CollectorConfig } from "../lib/colgenTypes";
import { CollectorConfigPage, FILE_NAME, downloadHref, openInLint } from "./collectorConfig";
import { KEY } from "./collectorLint";

const answer: CollectorConfig = {
  yaml: "receivers:\n  otlp: {}\n",
  notes: ['Destination "x" injects faults: the Collector has no equivalent.'],
  diagnostics: [{ severity: "warning", message: "unused", line: 2, col: 3, end_col: 7 }],
};

function stub(body: unknown, status = 200): void {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => Promise.resolve(new Response(JSON.stringify(body), { status }))),
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});

describe("helpers", () => {
  it("makes a data URL for the download", () => {
    expect(downloadHref("a: b\n")).toBe("data:application/yaml;charset=utf-8,a%3A%20b%0A");
    expect(FILE_NAME).toMatch(/\.yaml$/);
  });
  it("opens the text in the Lint tab", () => {
    openInLint("x: 1\n");
    expect(localStorage.getItem(KEY)).toBe("x: 1\n");
    expect(location.hash).toBe("#/lint");
  });
});

describe("CollectorConfigPage", () => {
  it("shows the config, the notes and the findings", async () => {
    stub(answer);
    render(<CollectorConfigPage />);
    const editor = await screen.findByLabelText<HTMLTextAreaElement>("Collector config");
    expect(editor.value).toBe(answer.yaml);
    screen.getByText(/injects faults/);
    screen.getByText("0 errors, 1 warning.");
    const link = screen.getByText<HTMLAnchorElement>("Download");
    expect(link.getAttribute("download")).toBe(FILE_NAME);
    fireEvent.input(editor, { target: { value: "edited: true\n" } });
    screen.getByText(/Edited/);
    fireEvent.click(screen.getByText("Open in Lint"));
    expect(localStorage.getItem(KEY)).toBe("edited: true\n");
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
