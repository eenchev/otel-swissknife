import { fireEvent, render, screen } from "@testing-library/preact";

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
      const empty = { processors: [], destinations: [], results: [], loads: [] };
      return Promise.resolve(new Response(JSON.stringify(empty)));
    }),
  );
}

describe("Composer", () => {
  afterEach(() => {
    sessionStorage.clear();
    vi.unstubAllGlobals();
  });

  it("has no mode tabs and shows the load generator on request", async () => {
    stubFetch();
    render(<Composer live={false} />);
    await screen.findByText("Compose a custom OTLP request");
    expect(screen.queryByText("Send once")).toBeNull();
    expect(screen.queryByText("Resend")).toBeNull();
    expect(screen.queryByText("Start load")).toBeNull();
    fireEvent.click(screen.getByText("Load generator…"));
    expect(screen.getByText("Start load")).toBeTruthy();
    fireEvent.click(screen.getByText("Hide load generator"));
    expect(screen.queryByText("Start load")).toBeNull();
  });

  it("opens captured data from Edit & resend", async () => {
    stubFetch();
    sessionStorage.setItem(
      "osk-composer-load",
      JSON.stringify({ signal: "logs", otlp: '{"resourceLogs":[]}' }),
    );
    render(<Composer live={false} />);
    await screen.findByText("Edit & resend captured data");
  });
});
