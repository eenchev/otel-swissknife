// The parts that the findings lenses of Insights share (checks, PII,
// duplicates, clock skew): the poll of a report, the card with its table
// and Clear, and the settings form.
import { type ComponentChildren, Fragment, type JSX } from "preact";
import { useState } from "preact/hooks";

import { api, message } from "../lib/api";
import { onMain } from "../lib/features";
import { fmtTime, shortDuration } from "../lib/format";
import { type MainField, useMainPublish } from "../pages/clusterPublish";
import { inputValue, useAttempt, usePoll } from "../lib/hooks";
import type { Signal } from "../lib/types";
import { Managed } from "./managed";
import { ErrorBanner, HeadAction, Loading } from "./ui";

/** useReport polls GET path?signal= and gives the report, reload and Clear. */
// eslint-disable-next-line @typescript-eslint/no-unnecessary-type-parameters -- the caller names the type of the answer
export function useReport<R>(
  path: string,
  signal: Signal,
  live: boolean,
): { rep: R | null; err: string | null; reload: () => void; clear: () => Promise<void> } {
  const url = `${path}?signal=${signal}`;
  const [rep, err, reload] = usePoll(() => api<R>(url), [url], 3000, live);
  const clear = async (): Promise<void> => {
    await api(url, { method: "DELETE" });
    reload();
  };
  return { rep, err, reload, clear };
}

/** FindingsCard is a card with a title, Clear, an optional part, and a table of rows. */
export function FindingsCard<T>(props: {
  title: ComponentChildren;
  clear: () => Promise<void>;
  /** resetAt is the clear of Main (its reset_at), if any. */
  resetAt?: string | null;
  tools?: ComponentChildren; // in the head, before Clear
  children?: ComponentChildren; // between the head and the table
  // A column is its title, or [title, "num"] for a number column or
  // [title, "sr-only"] for a column whose title only screen readers read.
  columns: readonly (string | readonly [string, "num" | "sr-only"])[];
  rows: readonly T[];
  empty: string;
  rowKey: (r: T) => string;
  row: (r: T) => JSX.Element;
}): JSX.Element {
  const [err, attempt] = useAttempt();
  return (
    <div class="card flush">
      <div class="head">
        <h2>{props.title}</h2>
        {props.tools}
        <HeadAction
          icon="clear"
          label="Clear"
          title={
            onMain()
              ? "Hide the findings last seen before now, on Main only. It does not resolve them."
              : undefined
          }
          onClick={() => {
            attempt(props.clear);
          }}
        />
      </div>
      <ErrorBanner text={err} />
      {props.resetAt && (
        <div class="hint pad">
          Cleared on Main at {fmtTime(props.resetAt)}: the findings last seen before are hidden. A
          clear does not resolve an issue; a finding seen again shows its full count.
        </div>
      )}
      {props.children}
      {props.rows.length === 0 ? (
        <div class="empty">{props.empty}</div>
      ) : (
        <table>
          <thead>
            <tr>
              {props.columns.map((c) =>
                typeof c === "string" ? (
                  <th key={c}>{c}</th>
                ) : c[1] === "num" ? (
                  <th key={c[0]} class="num">
                    {c[0]}
                  </th>
                ) : (
                  <th key={c[0]}>
                    <span class="sr-only">{c[0]}</span>
                  </th>
                ),
              )}
            </tr>
          </thead>
          <tbody>
            {props.rows.map((r) => (
              <Fragment key={props.rowKey(r)}>{props.row(r)}</Fragment>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

/** Waiting shows the poll's error or a spinner until the report is there. */
export function Waiting(props: { err: string | null }): JSX.Element {
  return props.err ? <ErrorBanner text={props.err} /> : <Loading />;
}

/**
 * SettingsForm edits the settings of a detector with PUT path. On Main it
 * publishes field in the settings of the analyzers, with their preflight.
 */
export function SettingsForm(props: {
  path: string;
  field: MainField;
  fields: readonly (readonly [label: string, key: string, kind?: "number"])[];
  values: Record<string, string | number>;
  reload: () => void;
}): JSX.Element {
  const [vals, setVals] = useState(() =>
    Object.fromEntries(
      props.fields.map(([, k]) => [k, shortDuration(String(props.values[k] ?? ""))]),
    ),
  );
  const [err, setErr] = useState("");
  const apply = async (): Promise<void> => {
    const body = Object.fromEntries(
      props.fields.map(([, k, kind]) => [k, kind === "number" ? Number(vals[k]) : vals[k]]),
    );
    try {
      if (pub.main) {
        setErr((await pub.publish(body)) ?? "");
      } else {
        await api(props.path, { method: "PUT", body });
        setErr("");
      }
      props.reload();
    } catch (e) {
      setErr(message(e));
    }
  };
  const pub = useMainPublish(props.field);
  return (
    <Managed section={props.field} class="stack tight">
      <div class="inline align-end pad-wide">
        {props.fields.map(([label, k]) => (
          <label key={k} class="field">
            {label}
            <input
              value={vals[k]}
              onInput={(e) => {
                setVals({ ...vals, [k]: inputValue(e) });
              }}
            />
          </label>
        ))}
        <button disabled={pub.busy} onClick={() => void apply()}>
          {pub.main ? "Publish to analyzers" : "Apply"}
        </button>
        {err && <span class="hint">{err}</span>}
      </div>
      {pub.view}
    </Managed>
  );
}
