import { fireEvent, render, screen } from "@testing-library/preact";

import { setMain } from "../lib/features";
import { ServiceCard, parseKeys } from "./serviceAttrs";

describe("service attributes", () => {
  it("cannot be changed on Main", () => {
    setMain(true);
    render(<ServiceCard live={false} />);
    setMain(false);
    expect(screen.getByText(/config of each ingestor and analyzer/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Apply" })).toBeNull();
  });

  it("reads a comma-separated list", () => {
    expect(parseKeys(" app.name, ,k8s.deployment.name ")).toEqual([
      "app.name",
      "k8s.deployment.name",
    ]);
  });

  it("applies the keys with a PUT and shows the order", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        return Promise.resolve(new Response(JSON.stringify({ service_attributes: ["app.name"] })));
      }),
    );
    render(<ServiceCard live={false} />);
    await screen.findByText("Now: app.name → service.name");
    const input = screen.getByLabelText<HTMLInputElement>(/Service attributes/);
    expect(input.value).toBe("app.name");
    const apply = screen.getByRole<HTMLButtonElement>("button", { name: "Apply" });
    expect(apply.disabled).toBe(true);
    fireEvent.input(input, { target: { value: "app.name, team" } });
    fireEvent.click(apply);
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "PUT")).toBe(true);
    });
    const put = calls.find((c) => c.init?.method === "PUT");
    expect(JSON.parse((put?.init?.body as string | undefined) ?? "{}")).toEqual({
      service_attributes: ["app.name", "team"],
    });
  });
});
