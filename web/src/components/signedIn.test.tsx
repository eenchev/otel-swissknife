import { render, screen, waitFor } from "@testing-library/preact";

import { SignedIn } from "./signedIn";

function stub(body: string, status: number, type = "application/json"): void {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => Promise.resolve(new Response(body, { status, headers: { "Content-Type": type } }))),
  );
}

describe("SignedIn", () => {
  it("shows the OIDC user and a sign-out link", async () => {
    stub(JSON.stringify({ user: "dev@example.com", method: "oidc" }), 200);
    render(<SignedIn />);
    await waitFor(() => {
      expect(screen.getByText(/dev@example.com/)).toBeTruthy();
    });
    expect(screen.getByText("Sign out").getAttribute("href")).toBe("/auth/logout");
  });

  it("shows nothing when auth is off", async () => {
    stub("<html></html>", 200, "text/html");
    const { container } = render(<SignedIn />);
    await new Promise((r) => setTimeout(r, 10));
    expect(container.textContent).toBe("");
  });
});
