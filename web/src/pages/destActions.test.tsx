import { fireEvent, render, screen } from "@testing-library/preact";

import type { DestStatus } from "../lib/types";
import { Actions } from "./destinations";

const dialog = vi.hoisted(() => ({ yes: true, asked: [] as string[] }));
vi.mock("../components/dialog", () => ({
  askConfirm: (o: { title: string }) => {
    dialog.asked.push(o.title);
    return Promise.resolve(dialog.yes);
  },
  askText: () => Promise.resolve(null),
  tell: () => Promise.resolve(),
}));

function dest(batch: boolean): DestStatus {
  return { config: { name: "vendor", batch: { enabled: batch } } } as unknown as DestStatus;
}

describe("destination row actions", () => {
  it("shows only Edit and a menu with the other actions", () => {
    const onTest = vi.fn();
    const onBatches = vi.fn();
    render(
      <Actions
        d={dest(true)}
        run={vi.fn()}
        onEdit={vi.fn()}
        onTest={onTest}
        onBatches={onBatches}
      />,
    );
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Edit", "⋯"]);
    fireEvent.click(screen.getByLabelText("More actions"));
    const items = screen.getAllByRole("menuitem").map((b) => b.textContent);
    expect(items).toEqual(["Disable", "Test", "Batches", "Remove"]);
    fireEvent.click(screen.getByText("Test"));
    expect(onTest).toHaveBeenCalled();
  });

  it("escapes the name in the path", async () => {
    const urls: string[] = [];
    vi.stubGlobal("fetch", (url: string) => {
      urls.push(url);
      return Promise.resolve(new Response("{}"));
    });
    const d = { config: { name: "eu/west #1" } } as unknown as DestStatus;
    const run = (fn: () => Promise<unknown>): void => void fn();
    render(<Actions d={d} run={run} onEdit={vi.fn()} onTest={vi.fn()} onBatches={vi.fn()} />);
    fireEvent.click(screen.getByLabelText("More actions"));
    fireEvent.click(screen.getByText("Disable"));
    await vi.waitFor(() => {
      expect(urls).toEqual(["/api/v1/destinations/eu%2Fwest%20%231/disable"]);
    });
  });

  it("hides Batches without batching and asks before Remove", async () => {
    const run = vi.fn();
    dialog.yes = true;
    render(
      <Actions d={dest(false)} run={run} onEdit={vi.fn()} onTest={vi.fn()} onBatches={vi.fn()} />,
    );
    fireEvent.click(screen.getByLabelText("More actions"));
    expect(screen.queryByText("Batches")).toBeNull();
    fireEvent.click(screen.getByText("Remove"));
    expect(dialog.asked).toContain("Remove destination vendor?");
    await vi.waitFor(() => {
      expect(run).toHaveBeenCalled();
    });
  });
});
