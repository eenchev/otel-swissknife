import { describe, expect, it } from "vitest";
import {
  PACK,
  agentIds,
  agentPath,
  detokenize,
  encode,
  flamePath,
  frameAt,
  itemPath,
  itemSeqs,
  lastPage,
  listCapture,
  packEntry,
  packed,
  requestKey,
  sha256,
  tokenize,
  withoutOpAMPClient,
  withoutItems,
} from "../src/snapshot";

const AT = Date.parse("2026-12-17T10:00:00.000Z");

describe("requestKey", () => {
  it("sorts the query and hashes the body", async () => {
    const a = await requestKey("GET", new URL("https://x/api/v1/a?b=2&a=1"), "");
    expect(a).toBe("GET /api/v1/a?a=1&b=2");
    const b = await requestKey("POST", new URL("https://x/api/v1/a"), "{}");
    expect(b).toBe("POST /api/v1/a #" + (await sha256("{}")).slice(0, 16));
  });
});

describe("frameAt", () => {
  it("plays the frames in a loop, each for its recorded time", () => {
    const m = { frames: [0, 2000, 5000], length_ms: 7000 };
    const at = [0, 1999, 2000, 4999, 5000, 6999, 7000].map((now) => frameAt(m, now));
    expect(at.map((x) => x.frame)).toEqual([0, 0, 1, 1, 2, 2, 0]);
    expect(at.map((x) => x.loop)).toEqual([0, 0, 0, 0, 0, 0, 7000]);
  });
});

describe("packs", () => {
  it("gives each answer a line in a pack of its frame", () => {
    expect(packed(packEntry(3, 0))).toEqual({ file: "/snap/pack-3-0.jsonl", otlp: "/snap/otlp-3-0.jsonl", line: 0, frame: 3 });
    expect(packed(packEntry(12, 2 * PACK + 7))).toEqual({
      file: "/snap/pack-12-2.jsonl", otlp: "/snap/otlp-12-2.jsonl",
      line: 7,
      frame: 12,
    });
  });
});

describe("withoutItems", () => {
  it("removes the lost rows and keeps the tokens", () => {
    const text = '{"at":@@S-5@@,"items":[{"seq":2,"t":"@@T1@@"},{"seq":1,"m":@@M7@@}]}';
    expect(withoutItems(text, "c", new Set([itemPath("c", 2)]))).toBe('{"at":@@S-5@@,"items":[{"seq":1,"m":@@M7@@}]}');
  });
});

describe("tokens", () => {
  const value = {
    iso: "2026-12-17T09:59:00Z",
    nanos: String(BigInt(AT - 1000) * 1_000_000n),
    secs: AT / 1000 - 5,
    fsecs: AT / 1000 - 0.5,
    ms: AT - 2000,
    old: "2020-01-01T00:00:00Z",
    oldNanos: "1577836800000000000",
    count: 42,
    text: "hello",
    list: [null, true],
  };

  it("replaces the recent times only", () => {
    const t = tokenize(value, AT) as Record<string, unknown>;
    expect(t.iso).toBe("@@T-60000@@");
    expect(t.nanos).toBe("@@N-1000@@");
    expect(t.secs).toEqual({ __token: "@@s-5000@@" });
    expect(t.fsecs).toEqual({ __token: "@@S-500@@" });
    expect(t.ms).toEqual({ __token: "@@M-2000@@" });
    expect(t.old).toBe(value.old);
    expect(t.oldNanos).toBe(value.oldNanos);
    expect(t.count).toBe(42);
    expect(t.list).toEqual([null, true]);
  });

  it("moves the times to now", () => {
    const now = AT + 3_600_000;
    const text = encode(tokenize(value, AT));
    expect(text).toContain('"secs":@@s-5000@@');
    const back = JSON.parse(detokenize(text, now)) as Record<string, unknown>;
    expect(back.iso).toBe("2026-12-17T10:59:00.000Z");
    expect(back.nanos).toBe(String(BigInt(now - 1000) * 1_000_000n));
    expect(back.secs).toBe(now / 1000 - 5);
    expect(back.fsecs).toBe(now / 1000 - 0.5);
    expect(back.ms).toBe(now - 2000);
    expect(back.text).toBe("hello");
  });
});

describe("profile flame graphs", () => {
  it("drops the mark of the next page of a list", () => {
    expect(lastPage({ items: [1], next_before: 5 })).toEqual({ items: [1] });
  });

  it("finds the item seqs of a list", () => {
    expect(itemSeqs({ items: [{ seq: 3 }, { seq: 0 }, { seq: "x" }, {}, { seq: 9 }] })).toEqual([3, 9]);
    expect(itemSeqs(undefined)).toEqual([]);
    expect(listCapture("/api/v1/captures/tail-logs/rows?limit=200")).toBe("tail-logs");
    expect(listCapture("/api/v1/captures/c1/items")).toBe("c1");
    expect(listCapture("/api/v1/captures/c1/items/7")).toBeUndefined();
    expect(listCapture("/api/v1/captures/c1/stream?limit=200")).toBeUndefined();
    expect(itemPath("tail-logs", 7)).toBe("/api/v1/captures/tail-logs/items/7");
  });

  it("gives the key that the item detail asks for", async () => {
    const ui = new URL(
      "http://x/api/v1/profiles/flame?" +
        new URLSearchParams({ sample_type: "", capture: "tail-profiles", seq: "7" }).toString(),
    );
    const rec = new URL("http://x" + flamePath("tail-profiles", 7));
    expect(await requestKey("GET", rec, "")).toBe(await requestKey("GET", ui, ""));
  });
});

describe("agents", () => {
  it("finds the agent ids and their detail requests", () => {
    expect(agentIds({ agents: [{ id: "a-1" }, { id: "" }, {}, { id: 3 }, { id: "b/2" }] })).toEqual(["a-1", "b/2"]);
    expect(agentIds(undefined)).toEqual([]);
    expect(agentPath("b/2")).toBe("/api/v1/opamp/agents/b%2F2");
  });

  it("leaves the group of the OpAMP client out of the self-metrics", () => {
    const value = { groups: [{ name: "opamp" }, { name: "opamp_client" }], x: 1 };
    expect(withoutOpAMPClient("/api/v1/self-metrics", value)).toEqual({ groups: [{ name: "opamp" }], x: 1 });
    expect(withoutOpAMPClient("/api/v1/other", value)).toBe(value);
    expect(withoutOpAMPClient("/api/v1/self-metrics", undefined)).toBeUndefined();
  });
});
