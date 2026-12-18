import { fireEvent, render, screen } from "@testing-library/preact";

import { ResponseMode } from "./responseMode";

describe("ResponseMode", () => {
  it("marks the mode and changes it on click", () => {
    const onChange = vi.fn();
    render(<ResponseMode mode="primary" onChange={onChange} />);
    expect(screen.getByText("primary").className).toBe("on");
    fireEvent.click(screen.getByText("async"));
    expect(onChange).toHaveBeenCalledWith("async");
  });

  it("keeps the help hidden until the ⓘ button is clicked", () => {
    render(<ResponseMode mode="async" onChange={() => undefined} />);
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(screen.getByLabelText("Help"));
    expect(screen.getByRole("dialog").textContent).toContain("Clients get OK");
  });
});
