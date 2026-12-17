import { VIRTUAL_MIN, windowOf } from "./virtual";

describe("windowOf", () => {
  const view = { top: 0, height: 300, rowH: 30 };
  it("renders a short list whole", () => {
    expect(windowOf(VIRTUAL_MIN - 1, view)).toEqual({
      start: 0,
      end: VIRTUAL_MIN - 1,
      padTop: 0,
      padBottom: 0,
    });
  });
  it("renders the rows near the view of a long list", () => {
    const w = windowOf(10_000, { ...view, top: 3000 });
    expect(w.start).toBe(85);
    expect(w.end).toBe(125);
    expect(w.padTop).toBe(85 * 30);
    expect(w.padBottom).toBe((10_000 - 125) * 30);
  });
  it("takes a row height of 0 as 30 px", () => {
    expect(windowOf(1000, { ...view, rowH: 0 }).end).toBe(25);
  });
  it("stops at the ends", () => {
    expect(windowOf(200, view).start).toBe(0);
    expect(windowOf(200, { ...view, top: 1e6 }).end).toBe(200);
  });
});
