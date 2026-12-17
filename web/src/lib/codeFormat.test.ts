import { describe, expect, it } from "vitest";

import { formatCode, formatOTTLLine } from "./codeFormat";

describe("formatCode", () => {
  it("formats JSON with 2-space indents", async () => {
    expect(await formatCode("json", '{"a":[1,2]}')).toEqual({
      text: '{\n  "a": [\n    1,\n    2\n  ]\n}',
    });
    expect(await formatCode("json", "{")).toHaveProperty("error");
  });
  it("formats YAML and keeps the comments", async () => {
    const r = await formatCode("yaml", "a:    1 # one\nb:\n      - x\n      - y\n");
    expect(r).toEqual({ text: "a: 1 # one\nb:\n  - x\n  - y\n" });
    const bad = await formatCode("yaml", "a: [1, 2\n");
    expect("error" in bad && bad.error).toMatch(/^Not valid YAML/);
  });
  it("formats OTTL line by line", async () => {
    expect(await formatCode("ottl", 'set( attributes["x"] ,"y" )  where  name=="a"\n\n')).toEqual({
      text: 'set(attributes["x"], "y") where name == "a"\n\n',
    });
  });
});

describe("formatOTTLLine", () => {
  it("spaces operators and word operators", () => {
    expect(formatOTTLLine('not IsMatch(name,"^x") and  duration>5')).toBe(
      'not IsMatch(name, "^x") and duration > 5',
    );
    expect(formatOTTLLine("  ")).toBe("");
    expect(formatOTTLLine('delete_key(attributes, "k") # drop it')).toBe(
      'delete_key(attributes, "k") # drop it',
    );
  });
});

describe("prettyJSON", () => {
  it("formats JSON and keeps other text", async () => {
    const { prettyJSON } = await import("./codeFormat");
    expect(prettyJSON('{"a":[1]}')).toBe('{\n  "a": [\n    1\n  ]\n}');
    expect(prettyJSON("{{now}}")).toBe("{{now}}");
  });
});
