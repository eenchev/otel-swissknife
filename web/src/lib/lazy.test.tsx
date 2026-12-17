import { render, screen } from "@testing-library/preact";
import { lazyPage } from "./lazy";

describe("lazyPage", () => {
  it("shows the page once its code loads", async () => {
    const Page = lazyPage(() => Promise.resolve((p: { name: string }) => <p>hello {p.name}</p>));
    render(<Page name="you" />);
    expect(await screen.findByText("hello you")).toBeTruthy();
  });
  it("says when the code does not load", async () => {
    const Page = lazyPage<object>(() => Promise.reject(new Error("offline")));
    render(<Page />);
    expect(await screen.findByText(/Could not load the page/)).toBeTruthy();
  });
});
