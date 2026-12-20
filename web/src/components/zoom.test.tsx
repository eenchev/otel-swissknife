import { fireEvent, render, screen } from "@testing-library/preact";
import { useState } from "preact/hooks";

import { type Zoom, ZoomBar, clampZoom, zoomBy } from "./zoom";

function Harness(): preact.JSX.Element {
  const [z, setZ] = useState<Zoom>(null);
  return <ZoomBar zoom={z} setZoom={setZ} box={{ current: null }} width={1000} label="map" />;
}

describe("zoom", () => {
  it("keeps the zoom in its range", () => {
    expect(clampZoom(10)).toBe(3);
    expect(clampZoom(0.1)).toBe(0.5);
    expect(zoomBy(2, 1.25, null, 1000)).toBe(2.5);
    expect(zoomBy(null, 2, null, 1000)).toBe(2);
  });

  it("zooms in and out, and Fit goes back", () => {
    render(<Harness />);
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "Fit" }).disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    expect(screen.getByText("125%")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    expect(screen.getByText("100%")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Fit" }));
    expect(screen.queryByText("100%")).toBeNull();
  });
});
