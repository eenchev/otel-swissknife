import { fireEvent, render, screen } from "@testing-library/preact";

import type { ItemRow } from "../lib/types";
import { ColumnPicker, hiddenColumns, hideable } from "./columnPicker";
import { ItemTable } from "./itemTable";

const rows: ItemRow[] = [
  {
    seq: 1,
    signal: "logs",
    captured: new Date().toISOString(),
    service: "svc",
    name: "hello",
    type: "INFO",
    status: "ok",
    item: {},
  },
];

function headers(): string[] {
  return screen.getAllByRole("columnheader").map((h) => h.textContent);
}

describe("ColumnPicker", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it("hides and shows columns of the list, per signal", () => {
    const onClose = vi.fn();
    render(
      <>
        <ColumnPicker signal="logs" onClose={onClose} />
        <ItemTable
          items={rows}
          signal="logs"
          sel={undefined}
          onOpen={vi.fn()}
          picked={new Set()}
          onPick={vi.fn()}
          onHover={vi.fn()}
        />
      </>,
    );
    expect(hideable("logs")).toEqual([
      "Service",
      "Severity",
      "Body",
      "Trace",
      "Attributes",
      "Backend",
    ]);
    expect(headers()).toContain("Service");
    fireEvent.click(screen.getByRole("switch", { name: "Service" }));
    fireEvent.click(screen.getByRole("switch", { name: "Backend" }));
    expect(headers()).not.toContain("Service");
    expect(headers()).not.toContain("Backend");
    expect(screen.getAllByRole("cell")).toHaveLength(headers().length);
    expect([...hiddenColumns("logs")].sort()).toEqual(["Backend", "Service"]);
    expect(hiddenColumns("traces").size).toBe(0);
    fireEvent.click(screen.getByRole("switch", { name: "Service" }));
    expect(headers()).toContain("Service");
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalled();
  });

  it("ignores a broken stored value", () => {
    localStorage.setItem("osk.hiddenColumns.logs", "{");
    expect(hiddenColumns("logs").size).toBe(0);
  });
});
