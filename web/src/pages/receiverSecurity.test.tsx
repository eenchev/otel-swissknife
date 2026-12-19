import { fireEvent, render, screen } from "@testing-library/preact";
import type { ReceiverStatus } from "../lib/types";
import { ReceiverCard } from "./receiverInfo";
import { loopback, securityText } from "./receiverSecurity";

const api = vi.fn((..._a: unknown[]) => Promise.resolve({}));
vi.mock("../lib/api", () => ({
  api: (...a: unknown[]) => api(...a),
  message: (e: unknown) => String(e),
}));

const recv = (
  kind: string,
  security?: ReceiverStatus["security"],
  cors?: object,
): ReceiverStatus => ({
  kind,
  running: true,
  address: "127.0.0.1:4318",
  config: { listen: "127.0.0.1:4318", max_request_mib: 16, cors: cors as never },
  security,
});

const done = vi.fn();

describe("receiver security", () => {
  it("names the protection", () => {
    expect(securityText(recv("grpc", { tls: true, mtls: true, tokens: 1 }))).toBe(
      "mTLS (client certificates) + bearer token",
    );
    expect(securityText(recv("grpc", { tls: true, mtls: false, tokens: 0 }))).toBe("TLS");
    expect(securityText(recv("grpc"))).toBe("");
  });

  it("knows loopback addresses", () => {
    expect(loopback("127.0.0.1:4317")).toBe(true);
    expect(loopback("[::1]:4317")).toBe(true);
    expect(loopback("0.0.0.0:4317")).toBe(false);
    expect(loopback("[::]:4317")).toBe(false);
    expect(loopback("localhost:4317")).toBe(true);
    expect(loopback("LocalHost:4317")).toBe(true);
    expect(loopback("app.localhost:4317")).toBe(true);
    expect(loopback("[::ffff:127.0.0.1]:4317")).toBe(true);
    expect(loopback("localhost.example.com:4317")).toBe(false);
    expect(loopback(":4317")).toBe(false);
  });

  it("is grey when set and a warning when not", () => {
    const { unmount } = render(
      <ReceiverCard r={recv("grpc", { tls: false, mtls: false, tokens: 2 })} onDone={done} />,
    );
    expect(screen.getByText(/Authentication: bearer token/)).toBeTruthy();
    expect(screen.queryByText("Unauthenticated.")).toBeNull();
    unmount();
    const open = {
      ...recv("grpc", { tls: true, mtls: false, tokens: 0 }),
      address: "0.0.0.0:4317",
    };
    const second = render(<ReceiverCard r={open} onDone={done} />);
    expect(screen.getByText("Unauthenticated.")).toBeTruthy();
    expect(screen.getByText(/The connection uses TLS/)).toBeTruthy();
    second.unmount();
    // A loopback receiver without auth is no warning (no false positive).
    render(<ReceiverCard r={recv("grpc", { tls: false, mtls: false, tokens: 0 })} onDone={done} />);
    expect(screen.queryByText("Unauthenticated.")).toBeNull();
    expect(screen.getByText(/only programs on this computer/)).toBeTruthy();
  });

  it("sends the CORS of the HTTP receiver", () => {
    render(<ReceiverCard r={recv("http", undefined, { allowed_origins: ["*"] })} onDone={done} />);
    fireEvent.input(screen.getByPlaceholderText("X-Tenant"), { target: { value: "X-A, X-B" } });
    fireEvent.click(screen.getByText("Apply & restart"));
    const body = (api.mock.calls[0]?.[1] as { body: { cors: object } }).body;
    expect(body.cors).toEqual({
      allowed_origins: ["*"],
      allowed_headers: ["X-A", "X-B"],
      max_age: 0,
    });
  });

  it("sends no CORS without origins", () => {
    api.mockClear();
    render(<ReceiverCard r={recv("http")} onDone={done} />);
    fireEvent.click(screen.getByText("Apply & restart"));
    const body = (api.mock.calls[0]?.[1] as { body: { cors?: object } }).body;
    expect(body.cors).toBeUndefined();
  });
});
