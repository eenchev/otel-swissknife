// Schema, semantic-convention and backend-limit issues seen in a signal's data.
import type { JSX } from "preact";

import { FindingsCard, useReport, Waiting } from "../components/findings";
import { HeadAction, Pill } from "../components/ui";
import { ago, fmtNum } from "../lib/format";
import type { CheckIssue, CheckReport, Signal } from "../lib/types";

const RULES: Record<string, string> = {
  missing_service_name: "missing service.name",
  wrong_type: "wrong type",
  deprecated_name: "deprecated name",
  non_standard_name: "non-standard name",
  invalid_metric_name: "invalid metric name",
  invalid_id: "invalid id",
  request_too_large: "request too large",
  attribute_name_too_long: "name too long",
  attribute_value_too_long: "value too long",
  too_many_attributes: "too many attributes",
  too_many_labels: "too many labels",
  log_body_too_large: "log body too large",
  too_many_series: "too many series",
  too_many_attribute_values: "too many values",
};

const PILL: Record<string, string> = { error: "error", warning: "warn", limit: "failing" };

function IssueRow({ is }: { is: CheckIssue }): JSX.Element {
  return (
    <tr>
      <td>
        <Pill state={PILL[is.level] ?? "warn"}>{RULES[is.rule] ?? is.rule}</Pill>
      </td>
      <td class="small">{is.where}</td>
      <td class="mono trunc">{is.subject}</td>
      <td class="small">
        {is.detail}
        {is.cause && (
          <div>
            most values: <span class="mono">{is.cause}</span>
          </div>
        )}
        {is.max ? <div class="hint">largest: {fmtNum(is.max)}</div> : null}
      </td>
      <td class="small trunc">
        {is.services.join(", ") || "–"}
        <div class="hint trunc">e.g. {is.example || "–"}</div>
      </td>
      <td class="num">{fmtNum(is.count)}</td>
      <td class="small hint">{ago(is.last_seen)}</td>
    </tr>
  );
}

// LIMITS_HREF opens the Backend limits form, below the destinations.
export const LIMITS_HREF = "#/pipeline?stage=destinations&show=limits";

export function Checks(props: { signal: Signal; live: boolean }): JSX.Element {
  const { rep, err, clear } = useReport<CheckReport>("/checks", props.signal, props.live);
  if (!rep) {
    return <Waiting err={err} />;
  }
  return (
    <FindingsCard
      resetAt={rep.reset_at}
      title={
        <>
          Schema, semantic-convention & limit checks · {fmtNum(rep.checked)} items checked
          {rep.overflow > 0 && ` · ${fmtNum(rep.overflow)} more not listed`}
        </>
      }
      tools={
        <div class="head-tools">
          <HeadAction icon="manage" label="Set the backend limits" href={LIMITS_HREF} />
        </div>
      }
      clear={clear}
      columns={["Check", "Where", "Name", "Problem", "Services", ["Count", "num"], "Last seen"]}
      rows={rep.issues}
      empty="No issues found."
      rowKey={(is) => is.rule + is.where + is.subject + is.detail}
      row={(is) => <IssueRow is={is} />}
    />
  );
}
