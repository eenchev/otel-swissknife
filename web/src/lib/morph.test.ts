import { morph, slideX } from "./morph";

function box(): {
  el: HTMLDivElement;
  animate: ReturnType<typeof vi.fn>;
  set: (h: number) => void;
} {
  const el = document.createElement("div");
  const animate = vi.fn();
  Object.assign(el, { animate });
  let h = 40;
  Object.defineProperty(el, "scrollHeight", { get: () => h });
  return { el, animate, set: (v) => (h = v) };
}

describe("morph", () => {
  it("animates only when the key changes and the height differs", () => {
    const { el, animate, set } = box();
    expect(morph(el, "folded")).toBe(false);
    set(300);
    expect(morph(el, "folded")).toBe(false);
    set(500);
    expect(morph(el, "open")).toBe(true);
    expect(animate).toHaveBeenCalledTimes(1);
    expect(morph(null, "x")).toBe(false);
  });

  it("fades in only the parts that are new", () => {
    const { el, set } = box();
    const old = document.createElement("div");
    el.append(old);
    morph(el, "folded");
    const fresh = document.createElement("div");
    const oldFade = vi.fn();
    const newFade = vi.fn();
    Object.assign(old, { animate: oldFade });
    Object.assign(fresh, { animate: newFade });
    el.prepend(fresh);
    set(500);
    expect(morph(el, "open")).toBe(true);
    expect(newFade).toHaveBeenCalledTimes(1);
    expect(oldFade).not.toHaveBeenCalled();
  });
});

describe("slideX", () => {
  it("slides from dx to the place", () => {
    const { el, animate } = box();
    expect(slideX(el, 0)).toBe(false);
    expect(slideX(null, 10)).toBe(false);
    expect(slideX(el, 188)).toBe(true);
    expect(animate.mock.calls[0]?.[0]).toEqual([
      { transform: "translateX(188px)" },
      { transform: "none" },
    ]);
  });
});
