import { morph } from "./morph";

describe("morph", () => {
  it("animates only when the key changes and the height differs", () => {
    const el = document.createElement("div");
    const animate = vi.fn();
    Object.assign(el, { animate });
    let h = 40;
    Object.defineProperty(el, "scrollHeight", { get: () => h });
    expect(morph(el, "folded")).toBe(false);
    h = 300;
    expect(morph(el, "folded")).toBe(false);
    h = 500;
    expect(morph(el, "open")).toBe(true);
    expect(animate).toHaveBeenCalledTimes(2);
    expect(morph(null, "x")).toBe(false);
  });
});
