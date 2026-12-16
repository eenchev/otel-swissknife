import { render, screen } from "@testing-library/preact";

import { Exemplars } from "./itemDetail";
import { traceHref } from "./trace";

describe("Exemplars", () => {
  it("links each exemplar to its trace and span", () => {
    render(
      <Exemplars
        list={[{ time: "t1", value: 3, trace_id: "abc", span_id: "def" }, { value: 1 }]}
      />,
    );
    const link = screen.getByText("abc");
    expect(link.getAttribute("href")).toBe("#/trace?id=abc&span=def");
    expect(screen.getByText("no trace")).toBeTruthy();
    expect(screen.getByText("Exemplars (2)")).toBeTruthy();
  });

  it("shows nothing without exemplars", () => {
    const { container } = render(<Exemplars list={[]} />);
    expect(container.innerHTML).toBe("");
    expect(traceHref("x")).toBe("#/trace?id=x");
  });
});
