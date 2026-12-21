import { render, screen } from "@testing-library/preact";

import { setMain } from "../lib/features";
import type { DestStatus } from "../lib/types";
import { Actions } from "./destinations";

afterEach(() => {
  setMain(false);
});

describe("destination actions on Main", () => {
  it("offers only Test and Batches, which run on the ingestor", () => {
    setMain(true);
    const d = { config: { name: "sink", batch: { enabled: true } } } as unknown as DestStatus;
    const noop = (): void => undefined;
    render(<Actions d={d} run={noop} onEdit={noop} onTest={noop} onBatches={noop} />);
    expect(screen.getByRole("button", { name: "Test" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Batches" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  });
});
