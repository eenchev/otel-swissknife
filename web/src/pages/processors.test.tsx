import { fireEvent, render, screen } from "@testing-library/preact";

import { StepCard } from "./processors";

describe("StepCard", () => {
  it("offers only the signals that have OTTL contexts", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ diagnostics: [] })))),
    );
    const props = { onChange: vi.fn(), onMove: vi.fn(), onDelete: vi.fn() };
    // As the proxy answers: profiles have no key.
    const contexts = { traces: ["span"], metrics: ["datapoint"], logs: ["log"] };
    const { rerender } = render(
      <StepCard
        p={{ name: "a", type: "filter", signal: "traces" }}
        contexts={contexts}
        {...props}
      />,
    );
    fireEvent.click(await screen.findByRole("combobox", { name: /Signal/ }));
    expect(screen.getAllByRole("option").map((o) => o.textContent.replace("✓", ""))).toEqual([
      "Traces",
      "Metrics",
      "Logs",
    ]);
    fireEvent.click(screen.getByRole("option", { name: /Logs/ }));
    expect(props.onChange).toHaveBeenLastCalledWith({
      name: "a",
      type: "filter",
      signal: "logs",
      context: undefined,
    });
    fireEvent.click(screen.getByRole("switch", { name: "enabled" }));
    expect(props.onChange).toHaveBeenLastCalledWith(expect.objectContaining({ enabled: false }));
    // A step of the config with a signal without contexts does not break the page.
    rerender(
      <StepCard
        p={{ name: "a", type: "filter", signal: "profiles" }}
        contexts={contexts}
        {...props}
      />,
    );
    expect(await screen.findByDisplayValue("a")).toBeTruthy();
  });
});
