// TimeRange picks an optional From and To time, in local time. The fields
// are text fields in the app's style (not the browser's own date picker),
// and a quick range sets From to some minutes ago.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { inputValue } from "../lib/hooks";
import { Select } from "./select";
import { ActIcon } from "./ui";

export interface Range {
  from: string; // local time "YYYY-MM-DDTHH:MM[:SS]", or empty for no limit
  to: string;
}

function parse(local: string): Date | undefined {
  if (!local) {
    return undefined;
  }
  const d = new Date(local);
  return Number.isNaN(d.getTime()) ? undefined : d;
}

// fromTime is the RFC 3339 start of a From value.
export function fromTime(local: string): string | undefined {
  return parse(local)?.toISOString();
}

/**
 * toTime is the RFC 3339 end of a To value. A value with whole seconds (or
 * minutes) ends at the end of that second (or minute): "15:42:53" keeps
 * the item received at 15:42:53.927.
 */
export function toTime(local: string): string | undefined {
  const d = parse(local);
  if (!d) {
    return undefined;
  }
  const time = local.split("T")[1] ?? "";
  const rest = time.length <= 5 ? 59_999 : time.includes(".") ? 0 : 999;
  return new Date(d.getTime() + rest).toISOString();
}

const pad = (n: number): string => String(n).padStart(2, "0");

/** localValue is the local "YYYY-MM-DDTHH:MM:SS" of d. */
export function localValue(d: Date): string {
  const day = `${String(d.getFullYear())}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return `${day}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

const TIME = String.raw`\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?`;
const FULL = new RegExp(String.raw`^(\d{4}-\d{2}-\d{2})[T ](${TIME})$`);
const ONLY_TIME = new RegExp(`^(${TIME})$`);

/**
 * normalize reads what a person typed: "YYYY-MM-DD HH:MM[:SS]", the same
 * with T, or only "HH:MM[:SS]" for today. It gives the Range value, "" for
 * an empty field, or undefined when the text is not a time.
 */
export function normalize(text: string, now = new Date()): string | undefined {
  const t = text.trim();
  if (!t) {
    return "";
  }
  const full = FULL.exec(t);
  const only = ONLY_TIME.exec(t);
  let v: string | undefined;
  if (full) {
    v = `${full[1] ?? ""}T${full[2] ?? ""}`;
  } else if (only) {
    v = `${localValue(now).slice(0, 10)}T${only[1] ?? ""}`;
  }
  return v && parse(v) ? v : undefined;
}

/** shown is the value as the field shows it, with a space in place of T. */
const shown = (v: string): string => v.replace("T", " ");

const QUICK = [
  { value: "", label: "Quick range" },
  { value: "5", label: "Last 5 minutes" },
  { value: "15", label: "Last 15 minutes" },
  { value: "60", label: "Last hour" },
  { value: "360", label: "Last 6 hours" },
  { value: "1440", label: "Last 24 hours" },
];

// TimeField keeps the typed text, and sends a change when it is a time.
function TimeField(props: {
  label: string;
  name: string;
  value: string;
  onChange: (v: string) => void;
}): JSX.Element {
  const { value, onChange } = props;
  const [text, setText] = useState(shown(value));
  const [bad, setBad] = useState(false);
  useEffect(() => {
    // A change from outside (a quick range, Clear, the URL) shows here.
    if (normalize(text) !== value) {
      setText(shown(value));
      setBad(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only outside changes
  }, [value]);
  return (
    <label class="time-field">
      <span>{props.label}</span>
      <input
        type="text"
        inputMode="numeric"
        autoComplete="off"
        spellcheck={false}
        placeholder="YYYY-MM-DD HH:MM:SS"
        aria-label={props.name}
        aria-invalid={bad ? true : undefined}
        title={bad ? "Use YYYY-MM-DD HH:MM:SS, or HH:MM for today" : undefined}
        value={text}
        onInput={(e) => {
          const t = inputValue(e);
          setText(t);
          const v = normalize(t);
          setBad(v === undefined);
          if (v !== undefined && v !== value) {
            onChange(v);
          }
        }}
        onBlur={() => {
          if (!bad) {
            setText(shown(value));
          }
        }}
      />
    </label>
  );
}

/** TimeRange is a From and a To field, a quick range and a clear button. label names the fields ("From A"). */
export function TimeRange(props: {
  value: Range;
  onChange: (r: Range) => void;
  label?: string;
}): JSX.Element {
  const { value, onChange } = props;
  const suffix = props.label ? ` ${props.label}` : "";
  return (
    <div class="time-range" role="group" aria-label={`Time range${suffix}`}>
      <TimeField
        label="From"
        name={`From${suffix}`}
        value={value.from}
        onChange={(v) => {
          onChange({ ...value, from: v });
        }}
      />
      <TimeField
        label="To"
        name={`To${suffix}`}
        value={value.to}
        onChange={(v) => {
          onChange({ ...value, to: v });
        }}
      />
      <Select
        class="time-quick"
        aria-label={`Quick range${suffix}`}
        value=""
        options={QUICK}
        onChange={(m) => {
          if (m) {
            onChange({ from: localValue(new Date(Date.now() - Number(m) * 60_000)), to: "" });
          }
        }}
      />
      {/* Always there, hidden when empty, so the layout does not move. */}
      <button
        class="head-act icon"
        aria-label={`Clear time range${suffix}`}
        title="Clear time range"
        hidden={!value.from && !value.to}
        onClick={() => {
          onChange({ from: "", to: "" });
        }}
      >
        <ActIcon name="close" size={14} />
      </button>
    </div>
  );
}
