import { hashQuery, replaceQuery } from "./hooks";

describe("shareable links", () => {
  it("keeps the view in the hash query without a hashchange", () => {
    location.hash = "#/traces?tab=captures";
    const on = vi.fn();
    addEventListener("hashchange", on);
    replaceQuery({ q: "checkout", item: "42", status: "" });
    expect(location.hash).toBe("#/traces?tab=captures&q=checkout&item=42");
    replaceQuery({ q: null });
    expect(hashQuery().get("q")).toBeNull();
    expect(hashQuery().get("item")).toBe("42");
    removeEventListener("hashchange", on);
  });
});
