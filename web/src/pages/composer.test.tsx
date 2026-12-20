import { render, screen } from "@testing-library/preact";

import { Composer } from "./composer";

function stubFetch(): void {
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) => {
      if (url.includes("/compose/templates")) {
        return Promise.resolve(new Response(JSON.stringify({ traces: ["span"] })));
      }
      if (url.includes("/compose/template")) {
        return Promise.resolve(new Response(JSON.stringify({ otlp: '{"resourceSpans":[]}' })));
      }
      const empty = { processors: [], contexts: {}, destinations: [], results: [], loads: [] };
      return Promise.resolve(new Response(JSON.stringify(empty)));
    }),
  );
}

describe("Composer", () => {
  afterEach(() => {
    sessionStorage.clear();
    vi.unstubAllGlobals();
  });

  it("shows the Send tabs and the load generator on the Load tab", async () => {
    stubFetch();
    const { unmount } = render(<Composer live={false} signal="traces" />);
    await screen.findByText("Compose a custom OTLP request");
    expect(screen.getByText("Compose").getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Load").getAttribute("href")).toBe(
      "#/composer?signal=traces&mode=load",
    );
    expect(screen.queryByText("Start load")).toBeNull();
    unmount();
    render(<Composer live={false} signal="traces" mode="load" />);
    expect(screen.getByText("Start load")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
  });

  it("does not send to a direct route with no destination", async () => {
    stubFetch();
    render(<Composer live={false} signal="traces" />);
    await screen.findByText("Compose a custom OTLP request");
    const send = screen.getByRole("button", { name: "Send" });
    expect((send as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText(/no destination \(choose one\)/)).toBeTruthy();
  });

  it("does not start load to a direct route with no destination", () => {
    stubFetch();
    render(<Composer live={false} signal="traces" mode="load" />);
    const start = screen.getByRole("button", { name: "Start load" });
    expect((start as HTMLButtonElement).disabled).toBe(true);
  });

  it("opens captured data from Edit & resend", async () => {
    stubFetch();
    sessionStorage.setItem(
      "osk-composer-load",
      JSON.stringify({ signal: "logs", otlp: '{"resourceLogs":[]}' }),
    );
    render(<Composer live={false} signal="traces" />);
    await screen.findByText("Edit & resend captured data");
  });

  it("has no signal picker and offers only the drafts of its signal", async () => {
    stubFetch();
    localStorage.setItem(
      "osk-drafts",
      JSON.stringify({ t1: { signal: "traces", otlp: "{}" }, l1: { signal: "logs", otlp: "{}" } }),
    );
    render(<Composer live={false} signal="traces" />);
    await screen.findByText("Compose a custom OTLP request");
    expect(screen.queryByLabelText("Signal")).toBeNull();
    expect(screen.getByText("t1")).toBeTruthy();
    expect(screen.queryByText("l1")).toBeNull();
    localStorage.clear();
  });
});
