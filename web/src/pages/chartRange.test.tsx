import { render, screen } from "@testing-library/preact";

import { InstanceSelect, LIVE_RANGE, missingNote } from "./chartRange";

describe("cluster history on Main", () => {
  it("offers the sum and each ingestor", () => {
    render(
      <InstanceSelect
        range={{
          ...LIVE_RANGE,
          instances: ["ing-a", "ing-b"],
          instance: "",
          setInstance: () => undefined,
        }}
      />,
    );
    expect(screen.getByRole("combobox", { name: "Ingestor" }).textContent).toContain(
      "All ingestors (2)",
    );
  });

  it("shows nothing outside Main", () => {
    const { container } = render(<InstanceSelect range={{ ...LIVE_RANGE, instances: ["a"] }} />);
    expect(container.textContent).toBe("");
  });

  it("names the ingestors that the sums leave out", () => {
    expect(missingNote({ ...LIVE_RANGE, missing: ["ing-b"] })).toContain("ing-b");
    expect(missingNote(LIVE_RANGE)).toBe("");
  });
});
