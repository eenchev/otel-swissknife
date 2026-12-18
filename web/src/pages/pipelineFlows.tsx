// The controls and the flow table of the Data flow card.
import type { JSX } from "preact";

import { Pill } from "../components/ui";
import { ago, fmtNum } from "../lib/format";
import { inputValue } from "../lib/hooks";
import {
  columnValues,
  FLOW_COLUMNS,
  type FlowColumn,
  flowKey,
  type MapFlow,
  type MapReport,
  senderOf,
  serviceOf,
} from "../lib/pipemap";
import { SIGNALS, SIGNAL_TITLES } from "../lib/types";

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
              <Pill state={f.active ? "ok" : "disabled"}>{f.signal}</Pill>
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
    <select
      aria-label="Signal"
      value={props.value}
      onChange={(e) => {
        props.set(inputValue(e));
      }}
    >
      <option value="">All signals</option>
      {SIGNALS.map((s) => (
        <option key={s} value={s}>
          {SIGNAL_TITLES[s]}
        </option>
      ))}
    </select>
  );
}

// ColumnFilter picks a role (a column) and one of its values, to filter the flows.
export function ColumnFilter(props: {
  flows: MapFlow[];
  col: FlowColumn | "";
  value: string;
  set: (col: FlowColumn | "", value: string) => void;
}): JSX.Element {
  const { col, value, set } = props;
  return (
    <>
      <select
        aria-label="Role"
        value={col}
        onChange={(e) => {
          set(inputValue(e) as FlowColumn | "", "");
        }}
      >
        <option value="">Role</option>
        {Object.entries(FLOW_COLUMNS).map(([k, c]) => (
          <option key={k} value={k}>
            {c.label}
          </option>
        ))}
      </select>
      <select
        aria-label="Filter value"
        value={value}
        disabled={!col}
        title={col ? undefined : "Pick a role first"}
        onChange={(e) => {
          set(col, inputValue(e));
        }}
      >
        <option value="">{col ? "Any" : "Value"}</option>
        {columnValues(props.flows, col).map((v) => (
          <option key={v} value={v}>
            {v || "(none)"}
          </option>
        ))}
      </select>
    </>
  );
}
