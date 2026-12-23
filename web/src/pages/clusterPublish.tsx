// On Main, the pipeline pages publish the cluster-wide desired settings:
// they keep the version that they loaded, change one field, publish with
// that version, and show what each ingestor did. Before Main publishes,
// each running ingestor checks the candidate (the preflight); a failed
// preflight blocks the publish until an editor publishes anyway
// (docs/cluster.md).
import type { JSX } from "preact";
import { useCallback, useEffect, useState } from "preact/hooks";

import { api, APIError, message } from "../lib/api";
import type { Convergence, Desired, DesiredView, Preflight } from "../lib/clusterTypes";
import { onMain, pipelineIngestor } from "../lib/features";
import { usePoll } from "../lib/hooks";
import { ErrorBanner, Pill } from "../components/ui";
import { STATUS_POLL } from "./clusterShared";

/** The role whose settings Main publishes. */
export type SettingsRole = "ingestor" | "analyzer";

/** settingsPath is the API path of the cluster-wide settings of a role. */
export function settingsPath(role: SettingsRole): string {
  return role === "analyzer" ? "/cluster/analyzer-settings" : "/cluster/settings";
}

/** How often a page asks if an ingestor applied a change. */
const OVERRIDE_POLL = 3000;

const pills: Record<string, string> = {
  applied: "ok",
  pending: "warn",
  rejected: "error",
  offline: "error",
  disabled: "disabled",
};

/** The revision without settings from Main (cluster.RevisionNone). */
const noRevision = "none";

/**
 * Revision shows a settings bundle or a build by the first 8 characters of its
 * digest; the title has all of them.
 */
export function Revision({ rev }: { rev: string }): JSX.Element {
  return rev === noRevision ? (
    <span class="hint" title="No settings from Main">
      config file only
    </span>
  ) : (
    <code title={rev}>{rev.slice(0, 8)}</code>
  );
}

/** Revisions is the revision in force, and the wanted one when it differs. */
function Revisions({ c }: { c: Convergence }): JSX.Element {
  if (c.state === "disabled") {
    return <Revision rev={noRevision} />;
  }
  const now = c.applied?.revision;
  if (c.state === "applied" || now === c.want_revision) {
    return <Revision rev={c.want_revision} />;
  }
  return (
    <>
      {now ? <Revision rev={now} /> : <span class="hint">unknown</span>}
      <span aria-label="wanted"> → </span>
      <Revision rev={c.want_revision} />
    </>
  );
}

export function States({
  rows,
  role = "ingestor",
}: {
  rows: Convergence[];
  role?: SettingsRole;
}): JSX.Element {
  if (rows.length === 0) {
    return <p class="hint">No {role} runs.</p>;
  }
  return (
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>{role === "analyzer" ? "Analyzer" : "Ingestor"}</th>
            <th>State</th>
            <th>Revision</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((c) => (
            <tr key={c.instance}>
              <td class="mono">{c.instance}</td>
              <td>
                <Pill state={pills[c.state] ?? "idle"}>{c.state}</Pill>
                {c.state === "disabled" && <div class="hint">Uses only its config file.</div>}
                {c.error && <div class="hint bad">{c.error}</div>}
              </td>
              <td class="small">
                <Revisions c={c} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** The cluster-wide settings that a page loaded, with their version. */
export type ClusterBase = Pick<Desired, "version" | "settings">;

/** staleText tells the user that someone else published first. */
export const staleText =
  "Someone published other cluster settings first. The page reloaded them: apply your change again.";

/** The result of a publish. */
export type Published =
  | { kind: "ok"; revision: string }
  | { kind: "stale" }
  | { kind: "preflight"; text: string; preflight: Preflight };

/** publishSettings publishes cluster-wide settings; force skips the preflight. */
export async function publishSettings(
  base: ClusterBase,
  settings: unknown,
  force?: Preflight,
  role: SettingsRole = "ingestor",
): Promise<Published> {
  const body = force
    ? { version: base.version, settings, force: true, preflight: force.id }
    : { version: base.version, settings };
  try {
    const d = await api<Desired>(settingsPath(role), { method: "PUT", body });
    return { kind: "ok", revision: d.revision ?? noRevision };
  } catch (e) {
    if (e instanceof APIError && e.status === 409) {
      return { kind: "stale" };
    }
    if (e instanceof APIError && e.status === 422 && typeof e.data === "object" && e.data) {
      return {
        kind: "preflight",
        text: e.message,
        preflight: (e.data as { preflight: Preflight }).preflight,
      };
    }
    throw e;
  }
}

/** useClusterBase loads the cluster-wide settings on Main (null elsewhere). */
export function useClusterBase(
  main: boolean,
  role: SettingsRole = "ingestor",
): [ClusterBase | null, () => Promise<ClusterBase>] {
  const [base, setBase] = useState<ClusterBase | null>(null);
  const load = useCallback(async (): Promise<ClusterBase> => {
    const v = await api<DesiredView>(settingsPath(role));
    const b = { version: v.cluster.version, settings: v.cluster.settings };
    setBase(b);
    return b;
  }, [role]);
  useEffect(() => {
    if (main) {
      load().catch(() => undefined);
    }
  }, [main, load]);
  return [base, load];
}

const preflightStates: Record<string, string> = {
  ok: "can apply it",
  rejected: "rejected it",
  error: "could not check it",
  waiting: "did not answer yet",
  timed_out: "did not answer in time",
};

/** PreflightFailed shows a failed preflight and offers publish anyway. */
export function PreflightFailed(props: {
  text: string;
  preflight: Preflight;
  force: () => void;
  role?: SettingsRole;
}): JSX.Element {
  const [sure, setSure] = useState(false);
  const p = props.preflight;
  return (
    <div class="banner error stack tight" role="alert">
      <div>{props.text}</div>
      <ul class="small">
        {p.members.map((m) => (
          <li key={m.instance_id}>
            <span class="mono">{m.instance_id}</span> {preflightStates[m.state] ?? m.state}
            {m.app_version && ` (version ${m.app_version})`}
            {m.error && `: ${m.error}`}
          </li>
        ))}
        {(p.offline ?? []).map((id) => (
          <li key={id}>
            <span class="mono">{id}</span> is offline: not checked
          </li>
        ))}
        {(p.disabled ?? []).map((id) => (
          <li key={id}>
            <span class="mono">{id}</span> uses only its config file: not checked
          </li>
        ))}
      </ul>
      {sure ? (
        <span class="inline">
          <span>
            The {props.role ?? "ingestor"}s that rejected it keep their settings and show rejected.
            The audit records this.
          </span>
          <button class="danger" onClick={props.force}>
            Publish anyway
          </button>
          <button
            onClick={() => {
              setSure(false);
            }}
          >
            Cancel
          </button>
        </span>
      ) : (
        <span>
          <button
            onClick={() => {
              setSure(true);
            }}
          >
            Publish anyway…
          </button>
        </span>
      )}
    </div>
  );
}

/** PublishState shows what each instance did with a published revision. */
export function PublishState({
  revision,
  role = "ingestor",
}: {
  revision: string;
  role?: SettingsRole;
}): JSX.Element | null {
  const [v] = usePoll(() => api<DesiredView>(settingsPath(role)), [revision, role], STATUS_POLL);
  const rows = v?.instances ?? [];
  const n = (s: string): number => rows.filter((c) => c.state === s).length;
  const done = n("applied");
  const total = rows.length - n("disabled"); // cluster.settings.enabled: false
  const rejected = n("rejected");
  const what =
    revision === noRevision
      ? "Published no settings"
      : `Published revision ${revision.slice(0, 8)}`;
  const text =
    total === 0
      ? `${what}. No ${role} uses the settings of Main.`
      : `${what}: applied on ${String(done)} of ${String(total)} ${role}s` +
        (rejected > 0 ? `, rejected on ${String(rejected)}` : "") +
        (n("pending") > 0 ? `, ${String(n("pending"))} pending` : "") +
        (n("offline") > 0 ? `, ${String(n("offline"))} offline` : "") +
        ".";
  return (
    <div class="card pad stack tight" role="status">
      <div class={rejected > 0 ? "bad-text" : undefined}>{text}</div>
      {rows.length > 0 && <States rows={rows} role={role} />}
    </div>
  );
}

/**
 * OverrideState tells on Main if the selected ingestor uses the changes of
 * its receivers and destinations: the page shows what the ingestor runs
 * now. saved changes after each change, to read the state again.
 */
export function OverrideState({ saved }: { saved: number }): JSX.Element | null {
  return onMain() ? <InstanceState id={pipelineIngestor()} role="ingestor" saved={saved} /> : null;
}

/** InstanceState tells if an instance uses its overrides from Main. */
export function InstanceState(props: {
  id: string;
  role: SettingsRole;
  saved: number;
}): JSX.Element | null {
  const { id, role, saved } = props;
  const [v, err] = usePoll(
    () => api<DesiredView>(settingsPath(role)),
    [id, role, saved],
    OVERRIDE_POLL,
  );
  if (!v && !err) {
    return <span class="loading" hidden />; // Swap waits for it
  }
  const c = v?.instances?.find((x) => x.instance === id);
  if (!c || (c.want_instance_version === 0 && c.state !== "rejected")) {
    return null;
  }
  const texts: Record<string, string> = {
    pending: `The ${role} did not apply the last change yet.`,
    applied: `The ${role} uses the changes from Main.`,
    rejected: `The ${role} rejected the last change and keeps its previous settings.`,
    offline: `The ${role} is offline. It applies the last change when it runs again.`,
    disabled: `The ${role} uses only its config file: changes from Main have no effect.`,
  };
  return (
    <div class="card inline pad" role="status">
      <Pill state={pills[c.state] ?? "idle"}>{c.state}</Pill>
      <span class="hint">
        {texts[c.state]} <a href="#/cluster?tab=settings">Cluster settings</a>
      </span>
      {c.error && <span class="hint bad">{c.error}</span>}
    </div>
  );
}

/** A page's publish on Main: main is false outside Main. */
export interface MainPublish {
  main: boolean;
  /** busy is true while the ingestors check the candidate. */
  busy: boolean;
  /** The state of the last publish, to show under the form. */
  view: JSX.Element | null;
  /** publish returns an error text, or null. */
  publish: (value: unknown) => Promise<string | null>;
}

/** The fields that the pages of Main publish, by role. */
export type MainField = "processors" | "sampling" | "limits" | "duplicates" | "clock_skew";

/** useMainPublish publishes one field of the cluster settings on Main. */
export function useMainPublish(field: MainField): MainPublish {
  const main = onMain();
  const role: SettingsRole =
    field === "processors" || field === "sampling" ? "ingestor" : "analyzer";
  const [base, load] = useClusterBase(main, role);
  const [busy, setBusy] = useState(false);
  const [last, setLast] = useState<Published | null>(null);
  const [value, setValue] = useState<unknown>(null);
  const [err, setErr] = useState("");
  const run = async (v: unknown, force?: Preflight): Promise<string | null> => {
    if (!base) {
      return "The cluster settings are not loaded yet.";
    }
    setBusy(true);
    setValue(v);
    setErr("");
    try {
      const res = await publishSettings(base, { ...base.settings, [field]: v }, force, role);
      await load();
      setLast(res);
      return res.kind === "stale" ? staleText : null;
    } finally {
      setBusy(false);
    }
  };
  let view: JSX.Element | null = null;
  if (busy) {
    view = <div class="hint">Checking the change on the running {role}s…</div>;
  } else if (last?.kind === "ok") {
    view = <PublishState revision={last.revision} role={role} />;
  } else if (last?.kind === "preflight") {
    const pf = last.preflight;
    view = (
      <PreflightFailed
        text={last.text}
        preflight={pf}
        role={role}
        force={() => {
          run(value, pf).then(
            (e) => {
              setErr(e ?? "");
            },
            (e: unknown) => {
              setErr(message(e));
            },
          );
        }}
      />
    );
  }
  if (err) {
    view = (
      <>
        <ErrorBanner text={err} />
        {view}
      </>
    );
  }
  return { main, busy, view, publish: (v) => run(v) };
}

/** preflightFailedView shows a failed preflight; force asks to publish anyway. */
export function preflightFailedView(
  f: Extract<Published, { kind: "preflight" }>,
  force: () => void,
): JSX.Element {
  return <PreflightFailed text={f.text} preflight={f.preflight} force={force} />;
}
