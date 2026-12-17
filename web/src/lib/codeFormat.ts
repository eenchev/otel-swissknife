// Auto-format for the code editors. JSON and YAML are parsed and printed
// again with 2-space indents (YAML keeps its comments; the YAML parser
// loads on the first format, thus it is not in the main bundle). OTTL is formatted
// line by line: one space around operators and keywords, one after commas.
import { tokenize, type Lang, type Token } from "./highlight";

export type FormatResult = { text: string } | { error: string };

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

function formatJSON(text: string): FormatResult {
  try {
    return { text: JSON.stringify(JSON.parse(text), null, 2) };
  } catch (e) {
    return { error: "Not valid JSON: " + errText(e) };
  }
}

async function formatYAML(text: string): Promise<FormatResult> {
  const { parseDocument } = await import("yaml");
  const doc = parseDocument(text);
  const first = doc.errors[0];
  if (first) {
    return { error: "Not valid YAML: " + (first.message.split("\n")[0] ?? "") };
  }
  return { text: doc.toString({ indent: 2, lineWidth: 0 }).trimEnd() + "\n" };
}

const WORD_OPS = new Set(["where", "and", "or", "not"]);

// spaced tells if a token gets one space on each side.
function spaced(t: Token): boolean {
  return t.kind === "op" || (t.kind === "kw" && WORD_OPS.has(t.text));
}

function joinOTTL(tokens: Token[]): string {
  let out = "";
  let gap = false;
  for (const t of tokens) {
    if (t.kind === "com") {
      out += (out ? " " : "") + t.text;
      continue;
    }
    const pad = spaced(t);
    if (out && (gap || pad)) {
      out += " ";
    }
    out += t.text;
    gap = pad || t.text === ",";
  }
  return out;
}

// formatOTTLLine formats one statement or condition.
export function formatOTTLLine(line: string): string {
  const tokens = tokenize("ottl", line.trim())
    .flatMap((t) => (t.kind ? [t] : splitPlain(t.text)))
    .filter((t) => t.text.trim() !== "");
  return joinOTTL(tokens);
}

// splitPlain drops the spaces of plain text (paths, brackets, parens) and
// keeps commas apart.
function splitPlain(text: string): Token[] {
  return text
    .replace(/\s+/g, "")
    .split(/(,)/)
    .filter((s) => s !== "")
    .map((s) => ({ text: s }));
}

/** prettyJSON formats JSON text, or gives it back as it is when it is not JSON. */
export function prettyJSON(text: string): string {
  const r = formatJSON(text);
  return "text" in r ? r.text : text;
}

function formatOTTL(text: string): FormatResult {
  return { text: text.split("\n").map(formatOTTLLine).join("\n") };
}

export async function formatCode(lang: Lang, text: string): Promise<FormatResult> {
  switch (lang) {
    case "json":
      return formatJSON(text);
    case "yaml":
      return await formatYAML(text);
    case "ottl":
      return formatOTTL(text);
  }
}
