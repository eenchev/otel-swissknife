// Time range values of the item lists, and the helpers of the time picker.
// All times are local. A value is one of:
//   ""                     no limit
//   "now-15m"              a relative From: 15 minutes before now, at each load
//   "YYYY-MM-DDTHH:MM:SS"  a fixed local time (also "HH:MM" without seconds)

export interface Range {
  from: string;
  to: string;
}

const REL = /^now-(\d+)m$/;

const pad = (n: number): string => String(n).padStart(2, "0");

/** localValue is the local "YYYY-MM-DDTHH:MM:SS" of d. */
export function localValue(d: Date): string {
  return `${dayOf(d)}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/** dayOf is the local "YYYY-MM-DD" of d. */
export function dayOf(d: Date): string {
  return `${String(d.getFullYear())}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** relMinutes gives N of a "now-Nm" value, or undefined. */
export function relMinutes(v: string): number | undefined {
  const m = REL.exec(v);
  return m ? Number(m[1]) : undefined;
}

function parse(v: string): Date | undefined {
  if (!v) {
    return undefined;
  }
  const rel = relMinutes(v);
  const d = rel === undefined ? new Date(v) : new Date(Date.now() - rel * 60_000);
  return Number.isNaN(d.getTime()) ? undefined : d;
}

/** fromTime is the RFC 3339 start of a From value. */
export function fromTime(v: string): string | undefined {
  return parse(v)?.toISOString();
}

/**
 * toTime is the RFC 3339 end of a To value. A value with whole seconds (or
 * minutes) ends at the end of that second (or minute): "15:42:53" keeps
 * the item received at 15:42:53.927.
 */
export function toTime(v: string): string | undefined {
  const d = parse(v);
  if (!d) {
    return undefined;
  }
  const time = v.split("T")[1] ?? "";
  const rest = time.length <= 5 ? 59_999 : time.includes(".") ? 0 : 999;
  return new Date(d.getTime() + rest).toISOString();
}

/** A quick range of the picker. Today and Yesterday are fixed days. */
export interface Quick {
  label: string;
  range: (now: Date) => Range;
}

const rel = (label: string, minutes: number): Quick => ({
  label,
  range: () => ({ from: `now-${String(minutes)}m`, to: "" }),
});

function daysAgo(now: Date, n: number): string {
  return dayOf(new Date(now.getFullYear(), now.getMonth(), now.getDate() - n));
}

export const QUICK: Quick[] = [
  rel("Last 5 minutes", 5),
  rel("Last 15 minutes", 15),
  rel("Last 30 minutes", 30),
  rel("Last hour", 60),
  rel("Last 6 hours", 360),
  rel("Last 24 hours", 1440),
  { label: "Today", range: (now) => ({ from: `${daysAgo(now, 0)}T00:00:00`, to: "" }) },
  {
    label: "Yesterday",
    range: (now) => ({
      from: `${daysAgo(now, 1)}T00:00:00`,
      to: `${daysAgo(now, 1)}T23:59:59`,
    }),
  },
];

/** quickLabel is the label of the quick range that r is, or undefined. */
export function quickLabel(r: Range, now = new Date()): string | undefined {
  return QUICK.find((q) => {
    const v = q.range(now);
    return v.from === r.from && v.to === r.to;
  })?.label;
}

export const MONTHS = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
];

/** dayLabel is "19 Dec 2026" for "2026-12-19". */
export function dayLabel(day: string): string {
  const [y = "", m = "", d = ""] = day.split("-");
  return `${String(Number(d))} ${(MONTHS[Number(m) - 1] ?? "").slice(0, 3)} ${y}`;
}

/** clockOf is the "HH:MM:SS" of a fixed value. */
export function clockOf(v: string): string {
  const t = (v.split("T")[1] ?? "").slice(0, 8);
  return t.length === 5 ? `${t}:00` : t;
}

// short shows a fixed value: only the time for a day that is the same as
// same (today, or the From day), else "19 Dec 10:00:00".
function short(v: string, same: string): string {
  const day = v.slice(0, 10);
  return day === same ? clockOf(v) : `${dayLabel(day).slice(0, -5)} ${clockOf(v)}`;
}

/** summary is the text of the picker button for r. */
export function summary(given: Range, now = new Date()): string {
  // A value that is not a time (a bad shared link) is no limit, as in the API query.
  const r = {
    from: fromTime(given.from) ? given.from : "",
    to: toTime(given.to) ? given.to : "",
  };
  const quick = quickLabel(r, now);
  if (quick) {
    return quick;
  }
  const n = relMinutes(r.from);
  if (n !== undefined) {
    return `Last ${String(n)} minutes`;
  }
  const today = dayOf(now);
  if (!r.from) {
    return r.to ? `Until ${short(r.to, today)}` : "Any time";
  }
  const from = short(r.from, today);
  return r.to ? `${from} → ${short(r.to, r.from.slice(0, 10))}` : `${from} → now`;
}

/** typedClock formats the digits that a person types as "HH:MM:SS". */
export function typedClock(text: string): string {
  const d = text.replace(/\D/g, "").slice(0, 6);
  return d.replace(/^(\d{2})(\d)/, "$1:$2").replace(/^(\d{2}:\d{2})(\d)/, "$1:$2");
}

const CLOCK = /^([01]\d|2[0-3]):[0-5]\d(:[0-5]\d)?$/;

/** clockOK tells if c is a valid "HH:MM" or "HH:MM:SS". */
export function clockOK(c: string): boolean {
  return CLOCK.test(c);
}

/** The custom range of the picker: a day and a clock for each end; no day is no limit. */
export interface Draft {
  fromDay: string;
  fromClock: string;
  toDay: string;
  toClock: string;
}

const START = "00:00:00";
const END = "23:59:59";

/** draftOf is the custom range of r. A relative From becomes its fixed time now. */
export function draftOf(r: Range, now = new Date()): Draft {
  const n = relMinutes(r.from);
  const from = n === undefined ? r.from : localValue(new Date(now.getTime() - n * 60_000));
  return {
    fromDay: from.slice(0, 10),
    fromClock: from ? clockOf(from) : START,
    toDay: r.to.slice(0, 10),
    toClock: r.to ? clockOf(r.to) : END,
  };
}

const withSeconds = (c: string): string => (c.length === 5 ? `${c}:00` : c);

/** rangeOf is the Range of a custom range, or undefined when it is not valid. */
export function rangeOf(d: Draft): Range | undefined {
  if ((d.fromDay && !clockOK(d.fromClock)) || (d.toDay && !clockOK(d.toClock))) {
    return undefined;
  }
  const from = d.fromDay ? `${d.fromDay}T${withSeconds(d.fromClock)}` : "";
  const to = d.toDay ? `${d.toDay}T${withSeconds(d.toClock)}` : "";
  return from && to && from > to ? undefined : { from, to };
}

/** pickDay puts a calendar day in the custom range: the first tap is From, the next tap is To. */
export function pickDay(d: Draft, day: string, end: "from" | "to"): Draft {
  if (end === "from" || !d.fromDay) {
    return { ...d, fromDay: day, toDay: "" };
  }
  if (day < d.fromDay) {
    return { ...d, fromDay: day, toDay: d.fromDay };
  }
  return { ...d, toDay: day };
}

/** monthDays gives the days of the month view of "YYYY-MM", from Monday, with "" for the blanks. */
export function monthDays(month: string): string[] {
  const [y = 0, m = 1] = month.split("-").map(Number);
  const first = new Date(y, m - 1, 1);
  const blanks = (first.getDay() + 6) % 7;
  const count = new Date(y, m, 0).getDate();
  const days: string[] = Array.from({ length: blanks }, () => "");
  for (let i = 1; i <= count; i++) {
    days.push(`${month}-${pad(i)}`);
  }
  return days;
}

/** addMonths moves "YYYY-MM" by n months. */
export function addMonths(month: string, n: number): string {
  const [y = 0, m = 1] = month.split("-").map(Number);
  return dayOf(new Date(y, m - 1 + n, 1)).slice(0, 7);
}
