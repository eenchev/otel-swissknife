import { layoutClass } from "./app";

describe("layoutClass", () => {
  it("has no sidebar column on a page with no sidebar, and folds it on request", () => {
    expect(layoutClass(false, false)).toBe("layout no-side");
    expect(layoutClass(false, true)).toBe("layout no-side");
    expect(layoutClass(true, true)).toBe("layout side-folded");
    expect(layoutClass(true, false)).toBe("layout");
  });
});
