// Schema, semantic-convention and backend-limit issues seen in a signal's data.
import type { JSX } from "preact";

import { ErrorBanner, HeadAction, Loading, Pill } from "../components/ui";
import { api } from "../lib/api";
import { ago, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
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

export function Checks(props: { signal: Signal; live: boolean }): JSX.Element {
  const { signal, live } = props;
  const [rep, err, reload] = usePoll(
    () => api<CheckReport>(`/checks?signal=${signal}`),
    [signal],
    3000,
    live,
  );
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const clear = async (): Promise<void> => {
    await api(`/checks?signal=${signal}`, { method: "DELETE" });
    reload();
  };
  return (
    <div class="stack">
      <div class="card flush">
        <div class="head">
          <h2>
            Schema, semantic-convention & limit checks · {fmtNum(rep.checked)} items checked
            {rep.overflow > 0 && ` · ${fmtNum(rep.overflow)} more not listed`}
          </h2>
          <div class="head-tools">
            <a class="hint" href="#/pipeline?stage=destinations">
              Set the backend limits
            </a>
          </div>
          <HeadAction icon="clear" label="Clear" onClick={() => void clear()} />
        </div>
        {rep.issues.length === 0 ? (
          <div class="empty">No issues found.</div>
        ) : (
          <table>
            <thead>
              <tr>
                <th>Check</th>
                <th>Where</th>
                <th>Name</th>
                <th>Problem</th>
                <th>Services</th>
                <th class="num">Count</th>
                <th>Last seen</th>
              </tr>
            </thead>
            <tbody>
              {rep.issues.map((is) => (
                <IssueRow key={is.rule + is.where + is.subject + is.detail} is={is} />
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}
