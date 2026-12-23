import { afterEach, describe, expect, it, vi } from "vitest";

import { api, APIError, forgetAnswers } from "./api";

function answer(text: string, status = 200): void {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => Promise.resolve(new Response(text, { status }))),
  );
}

describe("api", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
    forgetAnswers();
  });

  it("gives the same object for the same GET answer", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    answer('{"n":1}');
    const a = await api<{ n: number }>("/same");
    vi.advanceTimersByTime(2000);
    const b = await api<{ n: number }>("/same");
    expect(b).toBe(a);
    answer('{"n":2}');
    vi.advanceTimersByTime(2000);
    const c = await api<{ n: number }>("/same");
    expect(c).not.toBe(a);
    expect(c.n).toBe(2);
  });

  it("gives a new object for each POST answer", async () => {
    answer('{"n":1}');
    const a = await api("/post", { method: "POST", body: {} });
    const b = await api("/post", { method: "POST", body: {} });
    expect(b).not.toBe(a);
  });

  it("shares one request between callers of the same path", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    answer('{"n":1}');
    const [a, b] = await Promise.all([api("/shared"), api("/shared")]);
    expect(b).toBe(a);
    expect(await api("/shared")).toBe(a); // a fresh answer is given again
    expect(fetch).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(1500);
    await api("/shared");
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("tells the ingestor of a failed action", async () => {
    answer('{"error":"no such destination","ingestor":"ing-1"}', 404);
    await expect(api("/test", { method: "POST" })).rejects.toThrow(
      "no such destination (ingestor ing-1)",
    );
  });

  it("forgets the kept answers after a change", async () => {
    answer('{"n":1}');
    await api("/x");
    await api("/x", { method: "PUT", body: {} });
    await api("/x");
    expect(fetch).toHaveBeenCalledTimes(3);
  });

  it("does not keep an answer from during a change", async () => {
    let done: (r: Response) => void = () => undefined;
    const get = vi.fn(() => Promise.resolve(new Response('{"n":1}')));
    vi.stubGlobal("fetch", (_: string, o: { method: string }) =>
      o.method === "PUT" ? new Promise<Response>((r) => (done = r)) : get(),
    );
    const change = api("/x", { method: "PUT", body: {} });
    await api("/x"); // the old state
    done(new Response("{}"));
    await change;
    await api("/x");
    expect(get).toHaveBeenCalledTimes(2);
  });

  it("keeps the digits of 64-bit integers of items", async () => {
    answer('{"v":1234567890123456789}');
    expect(await api("/captures/c/items/1")).toEqual({ v: "1234567890123456789" });
  });

  it("throws the API error", async () => {
    answer('{"error":"nope"}', 404);
    await expect(api("/bad")).rejects.toEqual(new APIError("nope", 404, { error: "nope" }));
  });
});
