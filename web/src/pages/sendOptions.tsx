// Where a composed request goes and how it is changed before sending.
import type { ComponentChildren, JSX } from "preact";

import { Help } from "../components/popover";
import { Check } from "../components/ui";
import { inputValue } from "../lib/hooks";
import type { Processor } from "../lib/processors";
import { clean } from "../lib/processors";
import type { DestStatus, Signal } from "../lib/types";

export interface SendOptions {
  route: "direct" | "proxy";
  dest: string; // a configured destination's name
  repeat: number;
  shiftToNow: boolean;
  newIds: boolean;
  service: string;
  steps: Processor[]; // custom transform and filter steps (direct route)
}

export function defaultOptions(resend: boolean): SendOptions {
  return {
    route: "direct",
    dest: "",
    repeat: 1,
    shiftToNow: resend,
    newIds: false,
    service: "",
    steps: [],
  };
}

export function targetText(o: SendOptions): string {
  if (o.route === "proxy") {
    return "the proxy pipeline (all destinations)";
  }
  return o.dest ? `destination "${o.dest}"` : "no destination (choose one)";
}

// sendBody builds the /compose/send request.
export function sendBody(
  ed: { signal: Signal; text: string; origin: string },
  o: SendOptions,
): unknown {
  return {
    signal: ed.signal,
    otlp: ed.text,
    route: o.route,
    repeat: o.repeat,
    origin: ed.origin,
    edits: {
      shift_to_now: o.shiftToNow,
      new_ids: o.newIds,
      ...(o.service ? { set_resource: { "service.name": o.service } } : {}),
    },
    ...(o.route === "direct" ? { target: { destination: o.dest } } : {}),
    ...(o.route === "direct" && o.steps.length ? { processors: clean(o.steps) } : {}),
  };
}

type Set = (p: Partial<SendOptions>) => void;

function Route({ o, set, dests }: { o: SendOptions; set: Set; dests: DestStatus[] }): JSX.Element {
  return (
    <div class="form-grid">
      <label class="field">
        Route
        <select
          value={o.route}
          onChange={(e) => {
            set({ route: inputValue(e) === "proxy" ? "proxy" : "direct" });
          }}
        >
          <option value="direct">direct to one target</option>
          <option value="proxy">through the proxy (counted, captured, fanned out)</option>
        </select>
      </label>
      {o.route === "direct" && (
        <label class="field">
          Target
          <select
            value={o.dest}
            onChange={(e) => {
              set({ dest: inputValue(e) });
            }}
          >
            <option value="">choose a destination…</option>
            {dests.map((d) => (
              <option key={d.config.name} value={d.config.name}>
                {d.config.name} ({d.config.protocol} {d.config.endpoint})
              </option>
            ))}
          </select>
        </label>
      )}
      <label class="field">
        Repeat
        <input
          type="number"
          min="1"
          max="100"
          value={o.repeat}
          onInput={(e) => {
            set({ repeat: Number(inputValue(e)) });
          }}
        />
      </label>
    </div>
  );
}

export function SendOptionsCard(props: {
  opts: SendOptions;
  setOpts: (o: SendOptions) => void;
  dests: DestStatus[];
  children: ComponentChildren;
}): JSX.Element {
  const o = props.opts;
  const set: Set = (p) => {
    props.setOpts({ ...o, ...p });
  };
  return (
    <div class="card">
      <Route o={o} set={set} dests={props.dests} />
      {o.route === "direct" && (
        <div class="hint" style={{ marginTop: "8px" }}>
          Only destinations of the config file, and black holes.
          <Help doc="resend-and-composer.md">
            To send to another endpoint, add it to the config file and reload.
          </Help>
        </div>
      )}
      <div class="inline" style={{ marginTop: "12px" }}>
        <Check
          checked={o.shiftToNow}
          onChange={(shiftToNow) => {
            set({ shiftToNow });
          }}
        >
          shift timestamps to now
        </Check>
        <Check
          checked={o.newIds}
          onChange={(newIds) => {
            set({ newIds });
          }}
        >
          new trace/span ids
        </Check>
        <label class="check">
          service.name{" "}
          <input
            value={o.service}
            placeholder="unchanged"
            onInput={(e) => {
              set({ service: inputValue(e) });
            }}
          />
        </label>
      </div>
      {props.children}
    </div>
  );
}
