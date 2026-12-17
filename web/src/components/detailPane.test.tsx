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
});
