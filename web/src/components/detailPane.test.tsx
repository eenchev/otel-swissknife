import { fireEvent, render, screen } from "@testing-library/preact";
import { DetailPane } from "./detailPane";

describe("DetailPane", () => {
  it("has a back button only while something is open", () => {
    const onClose = vi.fn();
    const { rerender, container } = render(
      <DetailPane open={false} onClose={onClose} label="Item detail">
        <p>empty</p>
      </DetailPane>,
    );
    expect(screen.queryByText(/Back to the list/)).toBeNull();
    expect(container.querySelector(".detail.open")).toBeNull();
    rerender(
      <DetailPane open onClose={onClose} label="Item detail">
        <p>item</p>
      </DetailPane>,
    );
    expect(container.querySelector(".detail.open")).toBeTruthy();
    fireEvent.click(screen.getByText(/Back to the list/));
    expect(onClose).toHaveBeenCalled();
  });

  it("closes on Esc, but not while typing or when a view inside handled it", () => {
    const onClose = vi.fn();
    render(
      <DetailPane open onClose={onClose} label="Item detail">
        <input aria-label="field" />
      </DetailPane>,
    );
    fireEvent.keyDown(screen.getByLabelText("field"), { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
    const handled = new KeyboardEvent("keydown", { key: "Escape", cancelable: true });
    handled.preventDefault();
    window.dispatchEvent(handled);
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("ignores Esc while closed", () => {
    const onClose = vi.fn();
    render(
      <DetailPane open={false} onClose={onClose} label="Item detail">
        <p>empty</p>
      </DetailPane>,
    );
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
  });
});
