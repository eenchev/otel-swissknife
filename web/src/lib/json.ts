// JSON text with integers that a JavaScript number cannot hold (above 2^53),
// such as a 64-bit id: JSON.parse alone changes their last digits.

// BIG finds a number of 16 digits or more outside of quotes. It can also
// find one in a text; then the slower way runs for nothing.
const BIG = /(?:^|[\s:,[])-?\d{16}/;

type Reviver = (key: string, value: unknown, ctx?: { source?: string }) => unknown;

const parse = JSON.parse as (text: string, reviver?: Reviver) => unknown;
const rawJSON = (JSON as { rawJSON?: (text: string) => unknown }).rawJSON;

// revive gives make the source text of each integer that lost digits.
function revive(make: (source: string) => unknown): Reviver {
  return (_, v, ctx) =>
    typeof v === "number" && !Number.isSafeInteger(v) && ctx?.source && /^-?\d+$/.test(ctx.source)
      ? make(ctx.source)
      : v;
}

/** parseExact is JSON.parse, but an integer above 2^53 becomes a text with all its digits. */
export function parseExact(text: string): unknown {
  return BIG.test(text)
    ? parse(
        text,
        revive((s) => s),
      )
    : parse(text);
}

/** reformatJSON prints JSON text with 2-space indents. It throws when the text is not JSON. */
export function reformatJSON(text: string): string {
  if (!BIG.test(text)) {
    return JSON.stringify(parse(text), null, 2);
  }
  parse(text); // throws on bad text
  // An old browser has no rawJSON: the text stays as it is, with all digits.
  return rawJSON ? JSON.stringify(parse(text, revive(rawJSON)), null, 2) : text;
}

/** prettyJSON formats JSON text, or gives it back as it is when it is not JSON. */
export function prettyJSON(text: string): string {
  try {
    return reformatJSON(text);
  } catch {
    return text;
  }
}
