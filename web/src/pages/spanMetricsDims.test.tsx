import { fireEvent, render, screen } from "@testing-library/preact";

import { SpanMetrics } from "./spanMetrics";
import { dimErrors, dimsValid, globRegExp, type DimRow } from "./spanMetricsDims";

const rows = (...keys: string[]): DimRow[] => keys.map((key) => ({ key, value: "" }));

describe("globRegExp", () => {
  it("reads the connector glob syntax with . as the separator", () => {
    const re = globRegExp("k8s.*.name");
    expect(re?.test("k8s.pod.name")).toBe(true);
    expect(re?.test("k8s.a.b.name")).toBe(false);
    expect(globRegExp("k8s.**")?.test("k8s.a.b")).toBe(true);
    expect(globRegExp("http.{route,method}")?.test("http.method")).toBe(true);
    expect(globRegExp("a?c")?.test("abc")).toBe(true);
    expect(globRegExp("a[!x]c")?.test("abc")).toBe(true);
    expect(globRegExp("a[!x]c")?.test("axc")).toBe(false);
    expect(globRegExp("a\\*")?.test("a*")).toBe(true);
  });

  it("gives null for a bad glob", () => {
    for (const g of ["a[", "a]", "{a,b", "a}", "a[]", "a\\"]) {
      expect(globRegExp(g)).toBeNull();
    }
  });
});

describe("dimErrors", () => {
  it("accepts good and empty rows", () => {
    expect(dimErrors(rows("http.route", "", "k8s.*.name"))).toEqual(["", "", ""]);
  });

  it("marks each problem", () => {
    expect(
      dimErrors([
        { key: "", value: "x" },
        { key: "http route", value: "" },
        { key: "span.kind", value: "" },
        { key: "a", value: "" },
        { key: "a", value: "" },
        { key: "k8s.[", value: "" },
        { key: "service.*", value: "" },
        { key: "a*", value: "" },
      ]),
    ).toEqual([
      "Give a name for this default.",
      "A name cannot have spaces or control characters.",
      "span.kind is a default dimension.",
      "a is two times in the list.",
      "a is two times in the list.",
      "Bad glob: close each [ ] and { }.",
      "The glob matches the dimension service.name.",
      "The glob matches the dimension a.",
    ]);
    expect(dimsValid(rows("a"), rows("a"))).toBe(true);
    expect(dimsValid(rows("a"), rows("a b"))).toBe(false);
  });

  it("marks the row and blocks Preview", () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ captures: [] })))),
    );
    render(<SpanMetrics />);
    fireEvent.click(screen.getByLabelText("Add dimension to Calls only"));
    const name = screen.getByLabelText("Calls only 1: name or glob");
    fireEvent.input(name, { target: { value: "span.name" } });
    expect(name.getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("span.name is a default dimension.")).toBeTruthy();
    expect(screen.getByText<HTMLButtonElement>("Preview").disabled).toBe(true);
    fireEvent.input(name, { target: { value: "http.request.method" } });
    expect(name.getAttribute("aria-invalid")).toBeNull();
    expect(screen.getByText<HTMLButtonElement>("Preview").disabled).toBe(false);
  });
});
