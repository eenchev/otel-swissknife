import { render } from "@testing-library/preact";

import { ExpiredNote } from "./items";

describe("ExpiredNote", () => {
  it("tells that older items expired when the list ends near the raw horizon", () => {
    const h = "2026-12-20T10:00:00Z";
    const c = render(<ExpiredNote horizon={h} oldest="2026-12-20T10:01:00Z" />).container;
    expect(c.textContent).toContain("expired (raw retention)");
    expect(c.textContent).toContain("choose a longer time range");
  });

  it("says nothing when the capture size, not the retention, ends the list", () => {
    const far = render(
      <ExpiredNote horizon="2026-12-20T10:00:00Z" oldest="2026-12-20T11:00:00Z" />,
    );
    expect(far.container.textContent).toBe("");
    const none = render(<ExpiredNote oldest="2026-12-20T11:00:00Z" />);
    expect(none.container.textContent).toBe("");
  });
});
