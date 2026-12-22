import { fireEvent, render, screen } from "@testing-library/preact";

import { FIT, ZOOM_MAX, ZoomBar, clampView, moved, stageStyle, useViewport, zoomAt } from "./zoom";

function Harness(): preact.JSX.Element {
  const [frame, vp] = useViewport();
  return (
    <>
      <div ref={frame} data-testid="frame">
        <div data-testid="stage" class={vp.smooth ? "smooth" : ""} style={stageStyle(vp.view)} />
      </div>
      <ZoomBar vp={vp} moves={[{}, vi.fn()]} label="map" />
    </>
  );
}

import { resized } from "./zoom";

describe("resized", () => {
  it("shows the same part in a frame of another size", () => {
    expect(resized({ k: 2, x: -400, y: -200 }, [800, 400], [400, 200])).toEqual({
      k: 2,
      x: -200,
      y: -100,
    });
    expect(resized({ k: 2, x: -800, y: -400 }, [800, 400], [400, 600])).toEqual({
      k: 2,
      x: -400,
      y: -600,
    });
  });
});

describe("zoom", () => {
  it("keeps the view between Fit and the largest zoom, with no empty edge", () => {
    expect(clampView({ k: 0.5, x: 10, y: 10 }, 100, 50)).toEqual(FIT);
    expect(clampView({ k: 10, x: -1000, y: 5 }, 100, 50)).toEqual({ k: ZOOM_MAX, x: -300, y: 0 });
  });

  it("keeps the margin beside a narrow drawing out of view when zoomed", () => {
    // A box of 200 px with a drawing of 100 px in the middle (margin 50).
    expect(clampView({ k: 1, x: 0, y: 0 }, 200, 50, 50)).toEqual(FIT);
    // At 3×, the drawing is 300 px wide: its left edge (50 × 3) to the box edge.
    expect(clampView({ k: 3, x: 0, y: 0 }, 200, 50, 50).x).toBe(-150);
    expect(clampView({ k: 3, x: -1000, y: 0 }, 200, 50, 50).x).toBe(-250);
    // At 1.5×, the drawing (150 px) is narrower than the box: in the middle.
    expect(clampView({ k: 1.5, x: -40, y: 0 }, 200, 50, 50).x).toBe(-50);
  });

  it("zooms around a point, which stays in its place", () => {
    const v = zoomAt(FIT, 2, [50, 25], [100, 50]);
    expect(v).toEqual({ k: 2, x: -50, y: -25 });
    expect(zoomAt(v, 0.5, [10, 10], [100, 50])).toEqual(FIT);
  });

  it("moves with one pointer and zooms with two", () => {
    const start = { k: 2, x: -50, y: -25 };
    expect(moved({ start, points: [[10, 10]] }, [[30, 15]], [100, 50])).toEqual({
      k: 2,
      x: -30,
      y: -20,
    });
    const pinch = moved(
      {
        start: FIT,
        points: [
          [40, 25],
          [60, 25],
        ],
      },
      [
        [30, 25],
        [70, 25],
      ],
      [100, 50],
    );
    expect(pinch).toEqual({ k: 2, x: -50, y: -25 });
  });

  it("zooms in and out with the buttons, and Fit goes back", () => {
    render(<Harness />);
    const fit = screen.getByRole<HTMLButtonElement>("button", { name: "Fit" });
    expect(fit.disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    expect(screen.getByText("125%")).toBeTruthy();
    expect(screen.getByTestId("stage").className).toBe("smooth");
    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    expect(screen.getByText("156%")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    expect(screen.getByText("125%")).toBeTruthy();
    fireEvent.click(fit);
    expect(screen.queryByText("125%")).toBeNull();
    expect(screen.getByTestId("stage").getAttribute("style")).toContain("scale(1)");
  });

  it("zooms on Ctrl + wheel only", () => {
    render(<Harness />);
    const frame = screen.getByTestId("frame");
    fireEvent.wheel(frame, { deltaY: -300 });
    expect(screen.queryByText(/%$/)).toBeNull();
    fireEvent.wheel(frame, { deltaY: -300, ctrlKey: true });
    expect(screen.getByText("272%")).toBeTruthy();
  });
});
