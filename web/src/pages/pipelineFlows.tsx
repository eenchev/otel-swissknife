// The controls and the flow table of the Data flow card.
import type { JSX } from "preact";

import { SignalBadge } from "../components/ui";
import { ago, fmtNum } from "../lib/format";
import {
  columnValues,
  FLOW_COLUMNS,
  type FlowColumn,
  flowKey,
  type MapFlow,
  type MapNode,
  type MapReport,
  senderOf,
  serviceOf,
} from "../lib/pipemap";
import { SIGNALS, SIGNAL_TITLES } from "../lib/types";
import { Select } from "../components/select";

export function Flows(props: { rep: MapReport; flows: MapFlow[] }): JSX.Element {
  return (
    <table>
      <thead>
        <tr>
          <th>Signal</th>
          <th>Service</th>
          <th>Sender</th>
          <th>Receiver</th>
          <th class="num">Items</th>
          <th class="num">Items/s</th>
          <th class="num">Requests</th>
          <th>Last seen</th>
        </tr>
      </thead>
      <tbody>
        {props.flows.map((f) => (
          <tr key={flowKey(f)}>
            <td>
              <SignalBadge signal={f.signal} quiet={!f.active} />
            </td>
            <td class="trunc">{serviceOf(f)}</td>
            <td class="small trunc">{senderOf(f)}</td>
            <td class="small">{f.transport}</td>
            <td class="num">{fmtNum(f.items)}</td>
            <td class="num">{fmtNum(f.rate)}</td>
            <td class="num">{fmtNum(f.requests)}</td>
            <td class="small hint">{ago(f.last_seen)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

// TOP is the number of flows the table shows before "Show all".
export const TOP = 5;

// TopFlows shows the first TOP flows, and all of them on request.
export function TopFlows(props: {
  rep: MapReport;
  flows: MapFlow[];
  all: boolean;
  setAll: (v: boolean) => void;
}): JSX.Element {
  const more = props.flows.length - TOP;
  return (
    <>
      <Flows rep={props.rep} flows={props.all ? props.flows : props.flows.slice(0, TOP)} />
      {more > 0 && (
        <div class="inline pad-wide">
          <button
            class="ghost small"
            onClick={() => {
              props.setAll(!props.all);
            }}
          >
            {props.all
              ? `Show the top ${String(TOP)}`
              : `Show all ${String(props.flows.length)} flows`}
          </button>
        </div>
      )}
    </>
  );
}

/**
 * PipelineList is the pipelines as text under the map. Only a phone shows it:
 * there, the text in the map is too small to read. It folds out with the map.
 */
export function PipelineList(props: { pipelines: MapNode[]; open: boolean }): JSX.Element {
  return (
    <div class={props.open ? "map-steps open" : "map-steps"} inert={!props.open}>
      <div>
        {props.pipelines.map((p) => (
          <section key={p.id}>
            <h3>
              {p.label} <span class="hint">{fmtNum(p.items)} items</span>
            </h3>
            {p.rows?.map((r) => (
              <div key={r.kind + r.name} class="map-step">
                <span class="hint">{r.kind}</span>
                <span class="trunc">{r.name}</span>
                <span class="num">{r.value}</span>
              </div>
            ))}
            {!p.rows?.length && <div class="map-step hint">no steps</div>}
          </section>
        ))}
      </div>
    </div>
  );
}

export function FlowsHead(props: { selected?: string; clear: () => void }): JSX.Element {
  if (!props.selected) {
    return <div class="hint map-hint">Click a box to see only its flows.</div>;
  }
  return (
    <div class="hint map-hint">
      Only the flows through <b>{props.selected.slice(2)}</b>.{" "}
      <button class="ghost small" onClick={props.clear}>
        Show all
      </button>
    </div>
  );
}

export function SignalSelect(props: { value: string; set: (s: string) => void }): JSX.Element {
  return (
    <Select
      aria-label="Signal"
      value={props.value}
      options={[
        { value: "", label: "All signals" },
        ...SIGNALS.map((s) => ({ value: s, label: SIGNAL_TITLES[s] })),
      ]}
      onChange={props.set}
    />
  );
}

// ColumnFilter is the one filter control of the flows: a signal, a role (a
// column) and one of its values. The flows change only when a value is
// picked; until then the control shows all flows.
export function ColumnFilter(props: {
  signal: JSX.Element;
  flows: MapFlow[];
  col: FlowColumn | "";
  value: string;
  set: (col: FlowColumn | "", value: string) => void;
}): JSX.Element {
  const { col, value, set } = props;
  return (
    <span
      class={col ? "filter-pair set" : "filter-pair"}
      role="group"
      aria-label="Filter the flows: pick a signal, a role, then its value"
    >
      {props.signal}
      <Select
        aria-label="Role"
        value={col}
        options={[
          { value: "", label: "Filter by" },
          ...Object.entries(FLOW_COLUMNS).map(([k, c]) => ({ value: k, label: c.label })),
        ]}
        onChange={(v) => {
          set(v as FlowColumn | "", "");
        }}
      />
      <Select
        class="wide"
        aria-label="Filter value"
        value={value}
        disabled={!col}
        title={col ? "Pick a value to filter the flows" : "Pick a role first"}
        options={[
          { value: "", label: col ? `any ${FLOW_COLUMNS[col].label.toLowerCase()}` : "value" },
          ...columnValues(props.flows, col).map((v) => ({ value: v, label: v || "(none)" })),
        ]}
        onChange={(v) => {
          set(col, v);
        }}
      />
    </span>
  );
}
