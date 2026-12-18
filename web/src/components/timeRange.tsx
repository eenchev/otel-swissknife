// TimeRange picks an optional From and To time, in local time.
import type { JSX } from "preact";

import { inputValue } from "../lib/hooks";
import { ActIcon } from "./ui";

export interface Range {
  from: string; // datetime-local value, or empty for no limit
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
 * toTime is the RFC 3339 end of a To value. The picker shows whole
 * seconds (or minutes), so To is the end of that second (or minute):
 * "15:42:53" keeps the item received at 15:42:53.927.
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

export function TimeRange(props: { value: Range; onChange: (r: Range) => void }): JSX.Element {
  const { value, onChange } = props;
  const field = (key: keyof Range, label: string): JSX.Element => (
    <label class="time-field">
      <span>{label}</span>
      <input
        type="datetime-local"
        step={1}
        aria-label={label}
        value={value[key]}
        onInput={(e) => {
          onChange({ ...value, [key]: inputValue(e) });
        }}
      />
    </label>
  );
  return (
    <div class="time-range" role="group" aria-label="Time range">
      {field("from", "From")}
      {field("to", "To")}
      {/* Always there, hidden when empty, so the layout does not move. */}
      <button
        class="head-act icon"
        aria-label="Clear time range"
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
