import { describe, expect, it } from "vitest";

import { tokenize, type Lang } from "./highlight";

const kinds = (lang: Lang, line: string): string[] =>
  tokenize(lang, line)
    .filter((t) => t.kind)
    .map((t) => `${t.kind ?? ""}:${t.text}`);

describe("tokenize", () => {
  it("colors JSON keys, strings, numbers and keywords", () => {
    expect(kinds("json", '{"name": "a\\"b", "n": -1.5e3, "ok": true, "x": null}')).toEqual([
      "op:{",
      'key:"name"',
      "op::",
      'str:"a\\"b"',
      "op:,",
      'key:"n"',
      "op::",
      "num:-1.5e3",
      "op:,",
      'key:"ok"',
      "op::",
      "kw:true",
      "op:,",
      'key:"x"',
      "op::",
      "kw:null",
      "op:}",
    ]);
    expect(kinds("json", '"{{now-5s}}"')).toEqual(['str:"{{now-5s}}"']);
  });
  it("colors YAML keys, values, comments and env references", () => {
    expect(kinds("yaml", "  endpoint: localhost:4317 # main")).toEqual([
      "key:endpoint",
      "op::",
      "str:localhost:4317",
      "com:# main",
    ]);
    expect(kinds("yaml", "- name: x")).toEqual(["op:-", "key:name", "op::", "str:x"]);
    expect(kinds("yaml", "timeout: 10s")).toEqual(["key:timeout", "op::", "num:10s"]);
    expect(kinds("yaml", "insecure: true")).toEqual(["key:insecure", "op::", "kw:true"]);
    expect(kinds("yaml", "token: ${env:TOKEN}")).toEqual(["key:token", "op::", "var:${env:TOKEN}"]);
    expect(kinds("yaml", 'list: [a, "b"]')).toEqual([
      "key:list",
      "op::",
      "op:[",
      "str:a",
      "op:,",
      'str:"b"',
      "op:]",
    ]);
  });
  it("colors OTTL functions, keywords, strings and operators", () => {
    expect(kinds("ottl", 'set(span.name, "x") where span.status.code == 2')).toEqual([
      "fn:set",
      "key:span.name",
      'str:"x"',
      "kw:where",
      "key:span.status.code",
      "op:==",
      "num:2",
    ]);
    expect(
      kinds("ottl", 'attributes["k"] != nil and severity_number < SEVERITY_NUMBER_INFO'),
    ).toEqual([
      "key:attributes",
      'str:"k"',
      "op:!=",
      "kw:nil",
      "kw:and",
      "key:severity_number",
      "op:<",
      "num:SEVERITY_NUMBER_INFO",
    ]);
    expect(kinds("ottl", "nothing")).toEqual(["key:nothing"]);
    expect(kinds("ottl", "# note")).toEqual(["com:# note"]);
  });
  it("keeps all the text of a line", () => {
    const line = 'keep_keys(attributes, ["a", "b"]) where not IsMatch(name, "^x")';
    expect(
      tokenize("ottl", line)
        .map((t) => t.text)
        .join(""),
    ).toBe(line);
    expect(tokenize("yaml", "")).toEqual([]);
  });
});
