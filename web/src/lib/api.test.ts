import { afterEach, describe, expect, it, vi } from "vitest";

import { api, APIError } from "./api";

function answer(text: string, status = 200): void {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => Promise.resolve(new Response(text, { status }))),
  );
}

describe("api", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("gives the same object for the same GET answer", async () => {
    answer('{"n":1}');
    const a = await api<{ n: number }>("/same");
    const b = await api<{ n: number }>("/same");
    expect(b).toBe(a);
    answer('{"n":2}');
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

  it("throws the API error", async () => {
    answer('{"error":"nope"}', 404);
    await expect(api("/bad")).rejects.toEqual(new APIError("nope", 404));
  });
});
