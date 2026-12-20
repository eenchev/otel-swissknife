import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import { pick } from "../testPick";

import { Composer } from "./composer";

const CAPS = { captures: [{ id: "c1", name: "Live tail", tail: true, buffered: 3, capacity: 10 }] };

function stubFetch(): ReturnType<typeof vi.fn> {
  const f = vi.fn((url: string) => {
    if (url.includes("/compose/templates")) {
      return Promise.resolve(new Response(JSON.stringify({ traces: ["span"] })));
    }
    if (url.includes("/compose/template")) {
      return Promise.resolve(new Response(JSON.stringify({ otlp: '{"resourceSpans":[]}' })));
    }
    if (url.includes("/compose/from-capture")) {
      return Promise.resolve(new Response(JSON.stringify({ signal: "traces", otlp: "{}" })));
    }
    if (url.includes("/captures")) {
      return Promise.resolve(new Response(JSON.stringify(CAPS)));
    }
    const empty = { processors: [], contexts: {}, destinations: [], results: [], loads: [] };
    return Promise.resolve(new Response(JSON.stringify(empty)));
  });
  vi.stubGlobal("fetch", f);
  return f;
}

describe("Composer", () => {
  afterEach(() => {
    sessionStorage.clear();
    vi.unstubAllGlobals();
  });

  it("has two tabs and sends once or as a load run", async () => {
    stubFetch();
    render(<Composer live={false} signal="traces" />);
    await screen.findByText("Compose a custom OTLP request");
    expect(screen.getByText("Compose").getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Replay").getAttribute("href")).toBe(
      "#/composer?signal=traces&mode=replay",
    );
    expect(screen.queryByText("Resend")).toBeNull();
    expect(screen.queryByText("Start load")).toBeNull();
    expect(screen.getByLabelText("Repeat")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Load" }));
    expect(screen.getByText("Start load")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
    expect(screen.queryByLabelText("Repeat")).toBeNull();
  });

  it("loads the newest items of a capture from Start from", async () => {
    const f = stubFetch();
    render(<Composer live={false} signal="traces" />);
    await screen.findByText("Compose a custom OTLP request");
    const start = screen.getByRole("combobox", { name: "Start from" });
    await waitFor(() => {
      fireEvent.click(start);
      expect(screen.getByRole("option", { name: /capture: Live tail/ })).toBeTruthy();
      fireEvent.click(start);
    });
    pick(start, "c:c1");
    await screen.findByText("Edit & resend captured data");
    const call = f.mock.calls.find((c) => String(c[0]).includes("from-capture"));
    expect(JSON.parse((call?.[1] as RequestInit).body as string)).toEqual({
      capture: "c1",
      all: true,
    });
  });

  it("loads the capture of an old Resend link", async () => {
    stubFetch();
    render(<Composer live={false} signal="traces" capture="c1" resend />);
    await screen.findByText("Edit & resend captured data");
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
    render(<Composer live={false} signal="traces" how="load" />);
    const start = screen.getByRole("button", { name: "Start load" });
    expect((start as HTMLButtonElement).disabled).toBe(true);
  });

  it("follows a Load link on the open page", () => {
    stubFetch();
    const { rerender } = render(<Composer live={false} signal="traces" />);
    expect(screen.queryByRole("button", { name: "Start load" })).toBeNull();
    rerender(<Composer live={false} signal="traces" how="load" />);
    expect(screen.getByRole("button", { name: "Start load" })).toBeTruthy();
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
    fireEvent.click(screen.getByRole("combobox", { name: "Start from" }));
    expect(screen.getByRole("option", { name: "draft: t1" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: "draft: l1" })).toBeNull();
    localStorage.clear();
  });
});
