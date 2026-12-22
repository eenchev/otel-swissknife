// The remote config of an OpAMP agent: its status and an editor that sends
// a new config.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { LintEditor, type Mark } from "../components/lintEditor";
import { ErrorBanner, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { useDebounced } from "../lib/hooks";
import type { OpAMPAgent } from "../lib/opampTypes";
import { counts } from "./collectorLint";

// remoteState is the pill state of the remote config status.
const STATES: Record<string, string> = { applied: "ok", applying: "idle", failed: "error" };

export function remoteState(a: OpAMPAgent): string {
  return STATES[a.remote_config_status?.status ?? ""] ?? "disabled";
}

// remoteText is the remote config status as one line.
export function remoteText(a: OpAMPAgent): string {
  const st = a.remote_config_status;
  const sent = Boolean(a.remote_config);
  if (!st || (!sent && st.status === "unset")) {
    return sent ? "sent, no status yet" : "none sent";
  }
  const which = sent && !st.current ? " (of an older config)" : "";
  return st.status + which + (st.error ? ": " + st.error : "");
}

// OFFLINE tells why the agent actions are off.
export const OFFLINE = "The agent is offline. It must connect again to take a config or a restart.";

// Lint is the Collector lint of one config text: its marks, and the text
// that they are for (null before the first answer).
interface Lint {
  marks: Mark[];
  of: string | null;
}

// isKnife tells if the agent is another SwissKnife: it takes the sections of
// its own config file, not a Collector config (docs/opamp-client.md).
export function isKnife(a: OpAMPAgent): boolean {
  return a.name === "otel-swissknife";
}

// useLint gets the Collector lint marks of a config, as you type. With skip,
// there are no marks: the proxy checks the config when you apply it.
function useLint(text: string, skip: boolean): Lint {
  const [lint, setLint] = useState<Lint>({ marks: [], of: null });
  const src = useDebounced(text, 300);
  useEffect(() => {
    if (skip) {
      setLint({ marks: [], of: src });
      return;
    }
    let stale = false;
    api<{ diagnostics: Mark[] }>("/lint/collector", { method: "POST", body: { config: src } })
      .then((r) => {
        if (!stale) {
          setLint({ marks: r.diagnostics, of: src });
        }
      })
      .catch(() => {
        // No lint, no marks: the proxy lints the config again when you apply it.
        if (!stale) {
          setLint({ marks: [], of: src });
        }
      });
    return () => {
      stale = true;
    };
  }, [src, skip]);
  return lint;
}

// applyBlock tells why Apply is off, or is null when the config can go.
export function applyBlock(a: OpAMPAgent, text: string, lint: Lint): string | null {
  if (!a.connected) {
    return OFFLINE;
  }
  if (lint.of !== text) {
    return "Checking the config…";
  }
  const errs = lint.marks.filter((m) => m.severity === "error").length;
  if (errs > 0) {
    return `Fix the lint errors to apply the config (${String(errs)}).`;
  }
  return null;
}

function RemoteStatus({ a }: { a: OpAMPAgent }): JSX.Element {
  const st = a.remote_config_status;
  if (st?.status === "failed") {
    const which = a.remote_config && !st.current ? " (of an older config)" : "";
    return (
      <>
        <div class="hint">
          Status: <Pill state="error">failed{which}</Pill>
        </div>
        <ErrorBanner
          text={"The agent did not apply the config: " + (st.error ?? "no reason given")}
        />
      </>
    );
  }
  return (
    <div class="hint">
      Status: <Pill state={remoteState(a)}>{remoteText(a)}</Pill>
    </div>
  );
}

export function RemoteConfig(props: { a: OpAMPAgent; reload: () => void }): JSX.Element {
  const { a, reload } = props;
  const knife = isKnife(a);
  const [text, setText] = useState(
    () => a.remote_config ?? (knife ? "" : a.effective_config?.[0]?.body) ?? "",
  );
  const [err, setErr] = useState<string | null>(null);
  const lint = useLint(text, knife);
  const block = applyBlock(a, text, lint);
  const apply = async (): Promise<void> => {
    try {
      await api(`/opamp/agents/${encodeURIComponent(a.id)}/config`, {
        method: "PUT",
        body: { config: text },
      });
      setErr(null);
      reload();
    } catch (e) {
      setErr(message(e));
    }
  };
  return (
    <>
      <div class="section-title">Remote config</div>
      <RemoteStatus a={a} />
      {a.accepts_remote_config ? (
        <>
          {knife ? (
            <div class="hint">
              The sections of the otel-swissknife config file that this server manages, for example
              response_mode, processors or limits. The other sections stay as they are.
              <Help doc="opamp-client.md">
                Addresses, credentials and storage stay in the config file of the agent. A section
                that you remove here goes back to that file.
              </Help>
            </div>
          ) : (
            <div class="hint">
              The agent replaces its config with this text. Env refs such as{" "}
              <span class="mono">{"${env:VAR}"}</span> stay as they are: the agent reads them from
              its own environment. {counts(lint.marks)}
            </div>
          )}
          <LintEditor
            lang="yaml"
            value={text}
            onInput={setText}
            marks={lint.marks}
            actions={
              <>
                {block && <span class="hint">{block}</span>}
                <button class="primary" disabled={block !== null} onClick={() => void apply()}>
                  Apply
                </button>
              </>
            }
          />
          <ErrorBanner text={err} />
        </>
      ) : (
        <div class="empty">
          The agent does not accept remote configs.
          <Help doc="opamp.md">
            It has no AcceptsRemoteConfig capability. Run the Collector under the OpAMP supervisor
            to manage its config.
          </Help>
        </div>
      )}
    </>
  );
}
