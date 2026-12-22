import { describe, expect, it } from "vitest";

import { parseExact, prettyJSON } from "./json";

describe("prettyJSON", () => {
  it("formats JSON and keeps other text", () => {
    expect(prettyJSON('{"a":[1]}')).toBe('{\n  "a": [\n    1\n  ]\n}');
    expect(prettyJSON("{{now}}")).toBe("{{now}}");
  });
  it("keeps all digits of large integers", () => {
    expect(prettyJSON('{"t":1766400000123456789,"n":-9007199254740993,"f":1.50}')).toBe(
      '{\n  "t": 1766400000123456789,\n  "n": -9007199254740993,\n  "f": 1.5\n}',
    );
    expect(prettyJSON('{"t":1766400000123456789')).toBe('{"t":1766400000123456789');
  });
});

describe("parseExact", () => {
  it("gives large integers as text and the others as numbers", () => {
    expect(
      parseExact('{"id":1234567890123456789,"ok":9007199254740991,"n":[2, 0.1234567890123456]}'),
    ).toEqual({ id: "1234567890123456789", ok: 9007199254740991, n: [2, 0.1234567890123456] });
  });
});
