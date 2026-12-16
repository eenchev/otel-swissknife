import { render, screen, waitFor } from "@testing-library/preact";

import type { CheckReport } from "../lib/types";
import { Checks } from "./checks";

const report: CheckReport = {
  checked: 12,
  overflow: 0,
  issues: [
    {
      rule: "wrong_type",
      level: "error",
      where: "span",
      subject: "http.response.status_code",
      detail: "should be int, got string",
      example: "GET /pay",
      services: ["checkout"],
      count: 3,
      first_seen: new Date().toISOString(),
      last_seen: new Date().toISOString(),
    },
  ],
};

describe("Checks", () => {
  it("lists the issues", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(report)))),
    );
    render(<Checks signal="traces" live={false} />);
    await waitFor(() => {
      expect(screen.getByText("http.response.status_code")).toBeTruthy();
    });
    expect(screen.getByText("wrong type")).toBeTruthy();
    expect(screen.getByText(/12 items checked/)).toBeTruthy();
  });
});
