// Number, size and time formatting for the UI.

export function fmtNum(n: number | null | undefined, digits = 1): string {
  if (n === null || n === undefined || Number.isNaN(n)) {
    return "–";
  }
  const abs = Math.abs(n);
  if (abs >= 1e9) {
    return (n / 1e9).toFixed(digits) + "G";
  }
  if (abs >= 1e6) {
    return (n / 1e6).toFixed(digits) + "M";
  }
  if (abs >= 1e4) {
    return (n / 1e3).toFixed(digits) + "k";
  }
  if (Number.isInteger(n)) {
    return n.toLocaleString();
  }
  return n.toFixed(abs < 10 ? 2 : 1);
}

// fmtCount writes a count with its noun: 1 item, 2 items.
export function fmtCount(n: number, noun: string): string {
  return `${n.toLocaleString()} ${noun}${n === 1 ? "" : "s"}`;
}

const whole = new Intl.NumberFormat();

/** fmtFill is how full a buffer or a queue is: 1,000/5,000. */
export function fmtFill(used: number, size: number): string {
  return `${whole.format(used)}/${whole.format(size)}`;
}

/** shortDuration drops the zero parts of a duration of the API: 5m, not 5m0s. */
export function shortDuration(d: string): string;
export function shortDuration(d: string | undefined): string | undefined;
export function shortDuration(d: string | undefined): string | undefined {
  return d?.replace(/([hm])0s$/, "$1").replace(/h0m$/, "h");
}

// fmtAxis writes a number for a chart axis, with no trailing zeros
// (2.5, not 2.50).
export function fmtAxis(n: number): string {
  return fmtNum(n)
    .replace(/(\.\d*?)0+(?=\D*$)/, "$1")
    .replace(/\.(?=\D*$)/, "");
}

export function fmtBytes(bytes: number | undefined): string {
  if (!bytes) {
    return "0 B";
  }
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let n = bytes;
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  // Whole bytes: an estimated percentile can be a fraction of a byte.
  return (i === 0 ? String(Math.round(n)) : n.toFixed(1)) + " " + (units[i] ?? "");
}

// fmtBytesAxis writes a byte rate for a chart axis: 30 KiB/s, not 30.0 KiB/s.
export function fmtBytesAxis(bytes: number): string {
  return fmtBytes(bytes).replace(".0 ", " ") + "/s";
}

export function fmtTime(t: string | undefined): string {
  if (!t) {
    return "–";
  }
  const d = new Date(t);
  return (
    d.toLocaleTimeString([], { hour12: false }) + "." + String(d.getMilliseconds()).padStart(3, "0")
  );
}

export function ago(t: string | undefined, now = Date.now()): string {
  if (!t) {
    return "never";
  }
  const s = (now - new Date(t).getTime()) / 1000;
  if (s < 2) {
    return "just now";
  }
  if (s < 60) {
    return String(Math.round(s)) + "s ago";
  }
  if (s < 3600) {
    return String(Math.round(s / 60)) + "m ago";
  }
  return String(Math.round(s / 3600)) + "h ago";
}

export function fmtMs(ms: number | undefined): string {
  if (!ms) {
    return "–";
  }
  // A black hole answers in microseconds: "0.0 ms" looks like no data.
  return ms < 0.05 ? "< 0.1 ms" : ms.toFixed(1) + " ms";
}

// show renders an attribute value: objects as JSON, the rest as text.
export function show(v: unknown): string {
  if (typeof v === "object" && v !== null) {
    return JSON.stringify(v);
  }
  return String(v);
}

// parseHeaders reads "key: value" lines.
export function parseHeaders(text: string): Record<string, string> {
  const headers: Record<string, string> = {};
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    const i = line.indexOf(":");
    if (i > 0) {
      headers[line.slice(0, i).trim()] = line.slice(i + 1).trim();
    }
  }
  return headers;
}

export function splitList(text: string, sep: string | RegExp): string[] {
  return text
    .split(sep)
    .map((s) => s.trim())
    .filter(Boolean);
}

// orDash shows "–" for a missing or empty text.
export function orDash(s: string | undefined): string {
  return s === undefined || s === "" ? "–" : s;
}

/** duration is the time since t in its two largest units, such as "3 d 4 h". */
export function duration(t: string, now = Date.now()): string {
  let s = Math.max(0, Math.floor((now - Date.parse(t)) / 1000));
  const parts: string[] = [];
  for (const [unit, size] of [
    ["d", 86400],
    ["h", 3600],
    ["min", 60],
    ["s", 1],
  ] as const) {
    const n = Math.floor(s / size);
    s -= n * size;
    if (n > 0 || (unit === "s" && parts.length === 0)) {
      parts.push(`${String(n)} ${unit}`);
    }
  }
  return parts.slice(0, 2).join(" ");
}
