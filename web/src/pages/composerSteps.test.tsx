import { fireEvent, render, screen } from "@testing-library/preact";

import type { Processor, ProcessorList } from "../lib/processors";
import { ComposerSteps } from "./composerSteps";

const live: ProcessorList = {
  processors: [
    {
      name: "drop-health",
      type: "filter",
      signal: "traces",
      context: "span",
      conditions: ['attributes["http.route"] == "/health"'],
      items: 5,
      dropped: 1,
      errors: 0,
    },
  ],
  contexts: { traces: ["span"], metrics: ["datapoint"], logs: ["log"], profiles: [] },
};

describe("ComposerSteps", () => {
  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(live)))),
    );
  });

  it("adds steps and copies the live steps", async () => {
    const set = vi.fn<(s: Processor[]) => void>();
    render(<ComposerSteps steps={[]} setSteps={set} signal="traces" direct={true} />);
    const copy = await screen.findByText("Copy the live steps");
    await vi.waitFor(() => {
      expect(copy).not.toHaveProperty("disabled", true);
    });
    fireEvent.click(copy);
    expect(set).toHaveBeenLastCalledWith([expect.objectContaining({ name: "drop-health" })]);
    fireEvent.click(screen.getByText("+ Transform"));
    expect(set).toHaveBeenLastCalledWith([
      { name: "transform-1", type: "transform", signal: "traces", statements: [] },
    ]);
  });

  it("copies only the live steps of its signal and locks the signal", async () => {
    const set = vi.fn<(s: Processor[]) => void>();
    const { rerender } = render(
      <ComposerSteps steps={[]} setSteps={set} signal="logs" direct={true} />,
    );
    await screen.findByText(/The logs steps/);
    expect(screen.getByText("Copy the live steps")).toHaveProperty("disabled", true);
    const steps: Processor[] = [{ name: "a", type: "filter", signal: "logs", conditions: [] }];
    rerender(<ComposerSteps steps={steps} setSteps={set} signal="logs" direct={true} />);
    const signal = (await screen.findAllByRole("combobox")).find((b) =>
      b.textContent.includes("Logs"),
    );
    expect(signal).toHaveProperty("disabled", true);
  });

  it("has no steps for profiles", async () => {
    render(<ComposerSteps steps={[]} setSteps={vi.fn()} signal="profiles" direct={true} />);
    await screen.findByText("The profiles signal has no OTTL steps.");
    expect(screen.getByText("+ Filter")).toHaveProperty("disabled", true);
  });

  it("edits, moves and removes steps", async () => {
    const steps: Processor[] = [
      { name: "a", type: "filter", signal: "traces", conditions: ["1 == 1"] },
      { name: "b", type: "transform", signal: "traces", statements: [] },
    ];
    const set = vi.fn<(s: Processor[]) => void>();
    render(<ComposerSteps steps={steps} setSteps={set} signal="traces" direct={true} />);
    await screen.findByDisplayValue("a");
    // Move and Remove are in the ⋯ menu of each step.
    const menus = screen.getAllByRole("button", { name: "More actions" });
    fireEvent.click(menus[0] ?? document.body);
    fireEvent.click(screen.getByText("Move down"));
    expect(set).toHaveBeenLastCalledWith([steps[1], steps[0]]);
    fireEvent.click(menus[1] ?? document.body);
    fireEvent.click(screen.getByText("Remove"));
    expect(set).toHaveBeenLastCalledWith([steps[0]]);
    fireEvent.input(screen.getByDisplayValue("a"), { target: { value: "c" } });
    expect(set).toHaveBeenLastCalledWith([{ ...steps[0], name: "c" }, steps[1]]);
    fireEvent.click(screen.getByText("Remove all"));
    expect(set).toHaveBeenLastCalledWith([]);
  });

  it("tells when the OTTL check cannot run", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          url.includes("/lint/ottl")
            ? new Response(JSON.stringify({ error: "recorded demo" }), { status: 403 })
            : new Response(JSON.stringify(live)),
        ),
      ),
    );
    const steps: Processor[] = [{ name: "a", type: "filter", signal: "traces", conditions: ["x"] }];
    render(<ComposerSteps steps={steps} setSteps={vi.fn()} signal="traces" direct={true} />);
    expect(
      await screen.findByText(/The OTTL check did not run: recorded demo/, {}, { timeout: 2000 }),
    ).toBeTruthy();
  });

  it("tells that the proxy route uses the live steps", () => {
    render(<ComposerSteps steps={[]} setSteps={vi.fn()} signal="traces" direct={false} />);
    expect(screen.getByText(/proxy route uses the live steps/)).toBeTruthy();
    expect(screen.queryByDisplayValue("a")).toBeNull();
  });
});
