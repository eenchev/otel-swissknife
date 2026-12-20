import { render, screen } from "@testing-library/preact";

import type { ConfigFile } from "../lib/types";
import { UnsavedPill, pillText } from "./unsavedPill";

const file = (p: Partial<ConfigFile>): ConfigFile => ({
  path: "/c.yaml",
  writable: true,
  changed_on_disk: false,
  modified: false,
  autosave: false,
  diff: [],
  ...p,
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("pillText", () => {
  it("is empty when the file and the UI agree", () => {
    expect(pillText(null)).toBeNull();
    expect(pillText(file({}))).toBeNull();
  });

  it("counts the changed lines, and tells about the file", () => {
    const diff = [
      { op: "-", text: "a" },
      { op: "+", text: "b" },
      { op: " ", text: "c" },
    ] as ConfigFile["diff"];
    expect(pillText(file({ modified: true, diff }))?.[0]).toBe("2 unsaved changes");
    expect(pillText(file({ modified: true, diff: diff.slice(1, 2) }))?.[0]).toBe(
      "1 unsaved change",
    );
    expect(pillText(file({ changed_on_disk: true }))?.[0]).toBe("File changed");
    expect(pillText(file({ autosave_error: "disk full" }))?.[1]).toContain("disk full");
  });
});

describe("UnsavedPill", () => {
  it("links to Settings when the config differs from the file", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify(file({ modified: true, diff: [{ op: "+", text: "x" }] }))),
        ),
      ),
    );
    render(<UnsavedPill live={false} />);
    const link = (await screen.findByText("1 unsaved change")).closest("a");
    expect(link?.getAttribute("href")).toBe("#/settings");
  });
});
