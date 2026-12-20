import type { JSX } from "preact";
import { fireEvent, render, screen } from "@testing-library/preact";

import { clampWidth, useDetailWidth } from "../components/resizer";
import type { CaptureInfo } from "../lib/types";
import { SelectionBar, exportHref } from "./itemSelection";

const CAP = { id: "tail-traces" } as CaptureInfo;

describe("SelectionBar", () => {
  it("shows nothing without picked items", () => {
    const { container } = render(
      <SelectionBar capture={CAP} picked={new Set()} clear={() => undefined} />,
    );
    expect(container.innerHTML).toBe("");
  });

  it("acts on the picked items", () => {
    const clear = vi.fn();
    render(<SelectionBar capture={CAP} picked={new Set([2])} clear={clear} />);
    expect(screen.getByText("1 selected")).toBeTruthy();
    fireEvent.click(screen.getByText("Clear selection"));
    expect(clear).toHaveBeenCalled();
    expect(exportHref("tail-traces", new Set([1, 3]))).toBe(
      "/api/v1/captures/tail-traces/export?seq=3,1",
    );
  });
});

function Pane(): JSX.Element {
  const [style, handle] = useDetailWidth();
  return (
    <div data-testid="row" style={style}>
      {handle}
      <div />
    </div>
  );
}

describe("resizer", () => {
  it("keeps the pane between its limits and resets on double-click", () => {
    expect(clampWidth(100, 1000)).toBe(320);
    expect(clampWidth(900, 1000)).toBe(700);
    localStorage.setItem("osk-detail-width", "500");
    render(<Pane />);
    expect(screen.getByTestId("row").getAttribute("style")).toContain("500px");
    fireEvent.dblClick(screen.getByRole("separator"));
    expect(localStorage.getItem("osk-detail-width")).toBeNull();
  });
});
