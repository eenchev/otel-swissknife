import { fireEvent, render, renderHook, screen } from "@testing-library/preact";

import { setMain } from "../lib/features";
import type { RequestInfo } from "../lib/types";
import { RequestDetail, Requests, matches, useOpenRequest } from "./requests";

const req = (id: number, peer: string, ua: string): RequestInfo =>
  ({
    id,
    received: "2026-12-20T10:00:00Z",
    transport: "grpc",
    peer,
    user_agent: ua,
    items: 2,
    bytes: 100,
    status: "ok",
  }) as unknown as RequestInfo;

afterEach(() => {
  vi.unstubAllGlobals();
  setMain(false);
});

describe("matches", () => {
  it("finds the text in the client, the user agent or the transport", () => {
    const r = req(1, "10.0.0.1:5000", "grpc-go/1.86");
    expect(matches(r, "")).toBe(true);
    expect(matches(r, "GRPC-GO")).toBe(true);
    expect(matches(r, "10.0.0")).toBe(true);
    expect(matches(r, "curl")).toBe(false);
  });
});

describe("Requests", () => {
  it("shows the client on one line and filters by search", async () => {
    vi.stubGlobal("fetch", () =>
      Promise.resolve(
        new Response(
          JSON.stringify({ requests: [req(1, "a:1", "grpc-go/1"), req(2, "b:2", "curl/8")] }),
        ),
      ),
    );
    render(<Requests signal="traces" live={false} />);
    const cell = (await screen.findByText("a:1")).closest("td");
    expect(cell?.textContent).toBe("a:1 · grpc-go/1");
    expect(cell?.getAttribute("title")).toBe("a:1 · grpc-go/1");
    fireEvent.input(screen.getByLabelText("Search requests"), { target: { value: "curl" } });
    expect(screen.queryByText("a:1")).toBeNull();
    expect(screen.getByText("b:2")).toBeTruthy();
    expect(screen.getByText("Filters")).toBeTruthy();
  });
});

describe("useOpenRequest", () => {
  it("keeps the open request when newer ones push it out, until another opens", () => {
    const a = req(1, "a:1", "");
    const b = req(2, "b:2", "");
    const answered = { ...a, status: "error" };
    const { result, rerender } = renderHook(
      (p: { all: RequestInfo[]; open: number | null }) => useOpenRequest(p.all, p.open),
      {
        initialProps: { all: [a], open: null as number | null },
      },
    );
    expect(result.current).toBeUndefined();
    rerender({ all: [a], open: 1 });
    expect(result.current).toBe(a);
    rerender({ all: [answered], open: 1 });
    rerender({ all: [b], open: 1 });
    expect(result.current).toBe(answered);
    rerender({ all: [b], open: 2 });
    expect(result.current).toBe(b);
    rerender({ all: [b], open: null });
    expect(result.current).toBeUndefined();
  });
});

describe("Requests on Main", () => {
  it("has a Clear that hides, and no column of the distributed setup", async () => {
    setMain(true);
    const r = { ...req(1, "a:1", "curl/8"), source: { ingestor_id: "ing-a", event_id: "" } };
    vi.stubGlobal("fetch", () => Promise.resolve(new Response(JSON.stringify({ requests: [r] }))));
    render(<Requests signal="traces" live={false} />);
    expect(await screen.findByText("a:1")).toBeTruthy();
    expect(screen.queryByText("Ingestor")).toBeNull();
    expect(screen.getByTitle(/on Main only/)).toBeTruthy();
  });
});

describe("RequestDetail", () => {
  it("shows the ingestor that admitted the request", () => {
    const r = {
      ...req(3, "c:3", "curl/8"),
      destinations: [],
      source: {
        event_id: "e1",
        ingestor_id: "ing-a",
        boot_id: "boot-1",
        protocol: "otlp",
        transport: "http",
        encoding: "protobuf",
      },
    } as RequestInfo;
    render(<RequestDetail r={r} />);
    expect(screen.getByText("ing-a")).toBeTruthy();
    expect(screen.getByText("otlp / http / protobuf")).toBeTruthy();
  });
});
