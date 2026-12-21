// Where a composed request goes and how it is changed before sending.
import { onMain } from "../lib/features";
import type { ComponentChildren, JSX } from "preact";

import { Help } from "../components/popover";
import { Check } from "../components/ui";
import { inputValue } from "../lib/hooks";
import type { Processor } from "../lib/processors";
import { clean } from "../lib/processors";
import type { DestStatus, Signal } from "../lib/types";
import { Select } from "../components/select";

// targetLabel names a destination in the Target list: a black hole has no
// protocol or endpoint to show.
export function targetLabel(d: DestStatus): string {
  const c = d.config;
  if (onMain()) {
    return `${c.name} (on an ingestor)`;
  }
  return c.type === "blackhole"
    ? `${c.name} (black hole)`
    : `${c.name} (${c.protocol} ${c.endpoint})`;
}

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

function Route({
  o,
  set,
  dests,
  repeat,
}: {
  o: SendOptions;
  set: Set;
  dests: DestStatus[];
  repeat: boolean;
}): JSX.Element {
  return (
    <div class="form-grid">
      <label class="field">
        Route
        <Select
          value={o.route}
          options={[
            { value: "direct", label: "direct to one target" },
            { value: "proxy", label: "through the proxy (counted, captured, fanned out)" },
          ]}
          onChange={(v) => {
            set({ route: v === "proxy" ? "proxy" : "direct" });
          }}
        />
      </label>
      {o.route === "direct" && (
        <label class="field">
          Target
          <Select
            value={o.dest}
            options={[
              { value: "", label: "choose a destination…" },
              ...dests.map((d) => ({
                value: d.config.name,
                label: targetLabel(d),
              })),
            ]}
            onChange={(v) => {
              set({ dest: v });
            }}
          />
        </label>
      )}
      {repeat && (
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
      )}
    </div>
  );
}

export function SendOptionsCard(props: {
  opts: SendOptions;
  setOpts: (o: SendOptions) => void;
  dests: DestStatus[];
  repeat?: boolean; // show the Repeat field (not for a load run)
  head?: ComponentChildren; // above the route: how to send
  children: ComponentChildren;
}): JSX.Element {
  const o = props.opts;
  const set: Set = (p) => {
    props.setOpts({ ...o, ...p });
  };
  return (
    <div class="card">
      {props.head && <div class="mb-3">{props.head}</div>}
      <Route o={o} set={set} dests={props.dests} repeat={props.repeat ?? true} />
      {o.route === "direct" && (
        <div class="hint mt-2">
          Only destinations of the config file, and black holes.
          <Help doc="resend-and-composer.md">
            To send to another endpoint, add it to the config file and reload.
          </Help>
        </div>
      )}
      <div class="inline mt-3">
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
