import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import { pick } from "../testPick";
import type { CaptureInfo } from "../lib/types";
import { CaptureForm } from "./captureForm";

const META = { fields: ["name"], ops: ["eq", "neq", "regex", "not_regex", "exists"], types: [] };

function stub(persist: boolean): void {
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve(
        new Response(
          JSON.stringify(
            url.includes("/meta/") ? { ...META, persist } : { resource: [], item: [] },
          ),
        ),
      ),
    ),
  );
}

function persistSwitch(): HTMLInputElement {
  const label = screen.getByText(/keep in the capture store/);
  const input = label.closest("label")?.querySelector("input");
  if (!input) {
    throw new Error("no persist switch");
  }
  return input;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("CaptureForm", () => {
  it("names the operators in words", async () => {
    stub(true);
    render(
      <CaptureForm
        signal="traces"
        spec={null}
        onClose={() => undefined}
        onSaved={() => undefined}
      />,
    );
    const op = await screen.findByRole("combobox", { name: "Operator" });
    await waitFor(() => {
      expect(persistSwitch().disabled).toBe(false);
    });
    fireEvent.click(op);
    const labels = [...document.querySelectorAll("[role='option']")].map((o) =>
      o.textContent.replace("✓", ""),
    );
    expect(labels).toEqual(["is", "is not", "matches regex", "does not match regex", "exists"]);
    fireEvent.click(op);
    pick(op, "not_regex");
    expect(op.textContent).toContain("does not match regex");
  });

  it('opens a capture that has no "any" group', async () => {
    stub(true);
    const spec: CaptureInfo = {
      id: "config-1",
      name: "checkout flow",
      signal: "traces",
      match: [{ field: "service", op: "eq", value: "checkout" }],
      limits: { max_items: 500 },
      tail: false,
      paused: false,
      matched: 0,
      buffered: 0,
      capacity: 500,
      kept_ratio: 1,
    };
    render(
      <CaptureForm
        signal="traces"
        spec={spec}
        onClose={() => undefined}
        onSaved={() => undefined}
      />,
    );
    expect(await screen.findByDisplayValue("checkout flow")).toBeTruthy();
    expect(screen.getAllByRole("combobox", { name: "Operator" })).toHaveLength(1);
  });

  it("turns off the persist switch when no capture store is set", async () => {
    stub(false);
    render(
      <CaptureForm
        signal="traces"
        spec={null}
        onClose={() => undefined}
        onSaved={() => undefined}
      />,
    );
    await screen.findByRole("combobox", { name: "Operator" });
    expect(persistSwitch().disabled).toBe(true);
    expect(screen.getByText(/needs a capture store: file, SQLite or S3/)).toBeTruthy();
  });
});
