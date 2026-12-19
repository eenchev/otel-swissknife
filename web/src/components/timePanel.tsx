// TimePanel is the open time picker: quick ranges, and a custom range with
// a month calendar and a time for each end. A quick range applies at once.
// A custom range applies with Apply. The first tap on the calendar picks
// the From day, the next tap picks the To day (one day: tap it twice).
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { inputValue } from "../lib/hooks";
import {
  addMonths,
  clockOK,
  dayLabel,
  dayOf,
  draftOf,
  monthDays,
  MONTHS,
  pickDay,
  QUICK,
  quickLabel,
  rangeOf,
  typedClock,
  type Draft,
  type Range,
} from "../lib/timeRange";

const WEEK = ["Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"];

// gridKey moves the focus in the calendar: ← → by a day, ↑ ↓ by a week.
function gridKey(e: KeyboardEvent): void {
  const step = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 }[e.key];
  const grid = e.currentTarget as HTMLElement;
  const days = [...grid.querySelectorAll<HTMLButtonElement>("button")];
  const at = days.indexOf(document.activeElement as HTMLButtonElement);
  if (step === undefined || at < 0) {
    return;
  }
  e.preventDefault();
  days[Math.max(0, Math.min(days.length - 1, at + step))]?.focus();
}

function dayClass(day: string, d: Draft, today: string): string {
  const to = d.toDay || (d.fromDay ? today : "");
  const c = [day === today ? "today" : ""];
  if (day === d.fromDay || day === d.toDay) {
    c.push("end");
  } else if (d.fromDay && day > d.fromDay && day < to) {
    c.push("in");
  }
  return c.join(" ").trim();
}

function Calendar(props: {
  draft: Draft;
  month: string;
  setMonth: (m: string) => void;
  onPick: (day: string) => void;
  today: string;
}): JSX.Element {
  const { draft, month, today } = props;
  const [y = "", m = "1"] = month.split("-");
  const name = `${MONTHS[Number(m) - 1] ?? ""} ${y}`;
  const days = monthDays(month);
  // Only one day takes the Tab key: the From day, today, or the first day.
  const tab = [draft.fromDay, today, `${month}-01`].find((d) => days.includes(d));
  return (
    <div class="cal">
      <div class="cal-head">
        <button
          class="head-act icon"
          aria-label="Previous month"
          onClick={() => {
            props.setMonth(addMonths(month, -1));
          }}
        >
          ‹
        </button>
        <span aria-live="polite">{name}</span>
        <button
          class="head-act icon"
          aria-label="Next month"
          onClick={() => {
            props.setMonth(addMonths(month, 1));
          }}
        >
          ›
        </button>
      </div>
      <div class="cal-grid" role="group" aria-label={name} onKeyDown={gridKey}>
        {WEEK.map((w) => (
          <span key={w} class="cal-week" aria-hidden="true">
            {w}
          </span>
        ))}
        {days.map((day, i) =>
          day ? (
            <button
              key={day}
              type="button"
              class={dayClass(day, draft, today)}
              aria-label={dayLabel(day)}
              aria-pressed={day === draft.fromDay || day === draft.toDay}
              aria-current={day === today ? "date" : undefined}
              tabIndex={day === tab ? 0 : -1}
              onClick={() => {
                props.onPick(day);
              }}
            >
              {String(Number(day.slice(8)))}
            </button>
          ) : (
            <span key={`b${String(i)}`} />
          ),
        )}
      </div>
    </div>
  );
}

// Clock is the time of one end: digits only, the colons come by themselves.
function Clock(props: {
  name: string;
  value: string;
  disabled?: boolean;
  // off is the placeholder of a disabled field.
  off: string;
  onChange: (v: string) => void;
}): JSX.Element {
  const [touched, setTouched] = useState(false);
  const bad = !props.disabled && touched && !clockOK(props.value);
  return (
    <input
      class="clock"
      type="text"
      inputMode="numeric"
      autoComplete="off"
      spellcheck={false}
      maxLength={8}
      placeholder={props.disabled ? props.off : "HH:MM:SS"}
      aria-label={props.name}
      aria-invalid={bad ? true : undefined}
      title={bad ? "Use HH:MM:SS, 00:00:00 to 23:59:59" : undefined}
      disabled={props.disabled}
      value={props.disabled ? "" : props.value}
      onInput={(e) => {
        const t = typedClock(inputValue(e));
        // Show the formatted text also when Preact sees no change of value.
        e.currentTarget.value = t;
        props.onChange(t);
      }}
      onBlur={() => {
        setTouched(true);
      }}
    />
  );
}

// Ends are the From and To rows: a day button (it picks which end the next
// calendar tap sets) and a time field each. No From day is no limit, no To
// day is now.
function Ends(props: {
  draft: Draft;
  end: "from" | "to";
  suffix: string;
  set: (p: Partial<Draft>) => void;
  pickEnd: (e: "from" | "to") => void;
}): JSX.Element {
  const { draft, end, suffix, set } = props;
  const row = (e: "from" | "to", day: string, clock: string, none: string) => {
    const name = e === "from" ? "From" : "To";
    return (
      <>
        <span>{name}</span>
        <button
          type="button"
          class={end === e ? "day active" : "day"}
          aria-label={`${name} day${suffix}: ${day ? dayLabel(day) : none}`}
          onClick={() => {
            props.pickEnd(e);
          }}
        >
          {day ? dayLabel(day) : none}
        </button>
        <Clock
          name={`${name} time${suffix}`}
          value={clock}
          disabled={!day}
          off={e === "from" ? "" : "now"}
          onChange={(c) => {
            set(e === "from" ? { fromClock: c } : { toClock: c });
          }}
        />
      </>
    );
  };
  return (
    <div class="time-ends">
      {row("from", draft.fromDay, draft.fromClock, "No limit")}
      {row("to", draft.toDay, draft.toClock, "Now")}
    </div>
  );
}

// QuickList is the quick ranges. A tap applies one at once.
function QuickList(props: {
  current: string | undefined;
  suffix: string;
  onApply: (r: Range) => void;
}): JSX.Element {
  return (
    <div class="time-quick" role="group" aria-label={`Quick ranges${props.suffix}`}>
      {QUICK.map((q) => (
        <button
          key={q.label}
          type="button"
          aria-pressed={q.label === props.current}
          onClick={() => {
            props.onApply(q.range(new Date()));
          }}
        >
          {q.label}
        </button>
      ))}
    </div>
  );
}

/** TimePanel is the content of the open picker. */
export function TimePanel(props: {
  value: Range;
  suffix: string;
  onApply: (r: Range) => void;
  onCancel: () => void;
}): JSX.Element {
  const now = new Date();
  const today = dayOf(now);
  const [draft, setDraft] = useState(() => draftOf(props.value, now));
  // end is the end that the next calendar tap sets.
  const [end, setEnd] = useState<"from" | "to">(draft.fromDay && !draft.toDay ? "to" : "from");
  const [month, setMonth] = useState((draft.toDay || draft.fromDay || today).slice(0, 7));
  const set = (p: Partial<Draft>): void => {
    setDraft({ ...draft, ...p });
  };
  const pickEnd = (e: "from" | "to"): void => {
    setEnd(e);
    const day = e === "from" ? draft.fromDay : draft.toDay || draft.fromDay;
    setMonth((day || today).slice(0, 7));
  };
  const range = rangeOf(draft);
  const hint =
    end === "to" && draft.fromDay
      ? "Choose the last day, or apply to keep To at now."
      : "Choose the first day of the range.";
  return (
    <div class="time-panel-body">
      <QuickList
        current={quickLabel(props.value, now)}
        suffix={props.suffix}
        onApply={props.onApply}
      />
      <div class="time-custom">
        <Calendar
          draft={draft}
          month={month}
          setMonth={setMonth}
          today={today}
          onPick={(day) => {
            setDraft(pickDay(draft, day, end));
            setEnd(end === "to" && draft.fromDay ? "from" : "to");
          }}
        />
        <p class="hint">{hint}</p>
        <Ends draft={draft} end={end} suffix={props.suffix} set={set} pickEnd={pickEnd} />
        <div class="time-actions">
          {draft.toDay ? (
            <button
              type="button"
              class="ghost"
              onClick={() => {
                set({ toDay: "" });
              }}
            >
              To now
            </button>
          ) : null}
          <button type="button" class="ghost cancel" onClick={props.onCancel}>
            Cancel
          </button>
          <button
            type="button"
            class="primary"
            disabled={!range}
            title={range ? undefined : "From must be before To, and each time HH:MM:SS"}
            onClick={() => {
              if (range) {
                props.onApply(range);
              }
            }}
          >
            Apply
          </button>
        </div>
      </div>
    </div>
  );
}
