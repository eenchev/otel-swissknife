// Where a composed request goes and how it is changed before sending.
import type { ComponentChildren, JSX } from "preact";

import { Check } from "../components/ui";
import { parseHeaders } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { DestStatus, Signal } from "../lib/types";

export interface SendOptions {
  route: "direct" | "proxy";
  dest: string; // a destination's name, or "" for an ad-hoc endpoint
  endpoint: string;
  protocol: string;
  insecure: boolean;
  headers: string;
  repeat: number;
  shiftToNow: boolean;
  newIds: boolean;
  service: string;
}

export function defaultOptions(resend: boolean): SendOptions {
  return {
    route: "direct",
    dest: "",
    endpoint: "localhost:4317",
    protocol: "grpc",
    insecure: true,
    headers: "",
    repeat: 1,
    shiftToNow: resend,
    newIds: false,
    service: "",
  };
}

export function targetText(o: SendOptions): string {
  if (o.route === "proxy") {
    return "the proxy pipeline (all destinations)";
  }
  return o.dest ? `destination "${o.dest}"` : `${o.protocol} ${o.endpoint}`;
}

function target(o: SendOptions): unknown {
  if (o.dest) {
    return { destination: o.dest };
  }
  return {
    adhoc: {
      name: "ad-hoc",
      endpoint: o.endpoint,
      protocol: o.protocol,
      tls: { insecure: o.insecure },
      headers: parseHeaders(o.headers),
    },
  };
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
    ...(o.route === "direct" ? { target: target(o) } : {}),
  };
}

type Set = (p: Partial<SendOptions>) => void;

function AdHoc({ o, set }: { o: SendOptions; set: Set }): JSX.Element {
  return (
    <div class="form-grid" style={{ marginTop: "12px" }}>
      <label class="field" style={{ gridColumn: "span 2" }}>
        Endpoint
        <input
          class="mono"
          value={o.endpoint}
          onInput={(e) => {
            set({ endpoint: inputValue(e) });
          }}
        />
      </label>
      <label class="field">
        Protocol
        <select
          value={o.protocol}
          onChange={(e) => {
            set({ protocol: inputValue(e) });
          }}
        >
          <option>grpc</option>
          <option>http/protobuf</option>
          <option>http/json</option>
        </select>
      </label>
      <div style={{ alignSelf: "end" }}>
        <Check
          checked={o.insecure}
          onChange={(insecure) => {
            set({ insecure });
          }}
        >
          plaintext
        </Check>
      </div>
      <label class="field" style={{ gridColumn: "1/-1" }}>
        Headers ("key: value" per line)
        <textarea
          rows={2}
          value={o.headers}
          onInput={(e) => {
            set({ headers: inputValue(e) });
          }}
        />
      </label>
    </div>
  );
}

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
            <option value="">ad-hoc endpoint…</option>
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
      {o.route === "direct" && !o.dest && <AdHoc o={o} set={set} />}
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
