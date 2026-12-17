// Agents: the OpenTelemetry Collectors and SDKs that connect to the
// proxy's OpAMP server, with their health and config, a remote-config
// editor and a restart button.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Code } from "../components/code";
import { LintEditor, type Mark } from "../components/lintEditor";
import { ErrorBanner, Loading, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ago, fmtNum, fmtTime, orDash } from "../lib/format";
import { useDebounced, usePoll } from "../lib/hooks";
import type { OpAMPAgent, OpAMPAgents, OpAMPAttribute } from "../lib/opampTypes";
import { counts } from "./collectorLint";

// healthPill is the state and the text of an agent's health pill.
export function healthPill(a: OpAMPAgent): [string, string] {
  if (!a.connected) {
    return ["disabled", "offline"];
  }
  if (!a.health) {
    return ["idle", "no health"];
  }
  return a.health.healthy ? ["ok", "healthy"] : ["error", "unhealthy"];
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

function Attrs({ list }: { list: OpAMPAttribute[] }): JSX.Element {
  if (list.length === 0) {
    return <div class="hint">none</div>;
  }
  return (
    <div class="kv">
      {list.map((at) => [
        <span key={at.key}>{at.key}</span>,
        <span key={at.key + "="}>{at.value}</span>,
      ])}
    </div>
  );
}

function AgentTable(props: {
  agents: OpAMPAgent[];
  sel: string | undefined;
  onOpen: (id: string) => void;
}): JSX.Element {
  return (
    <table>
      <thead>
        <tr>
          <th>Health</th>
          <th>Name</th>
          <th>Version</th>
          <th>Host</th>
          <th>Last seen</th>
          <th>Capabilities</th>
        </tr>
      </thead>
      <tbody>
        {props.agents.map((a) => {
          const [state, text] = healthPill(a);
          return (
            <tr
              key={a.id}
              class={props.sel === a.id ? "clickable selected" : "clickable"}
              onClick={() => {
                props.onOpen(a.id);
              }}
            >
              <td>
                <Pill state={state}>{text}</Pill>
              </td>
              <td class="mono trunc" title={a.id}>
                {a.name || a.id}
              </td>
              <td class="small">{orDash(a.version)}</td>
              <td class="small trunc">{orDash(a.host)}</td>
              <td class="small hint">{ago(a.last_seen)}</td>
              <td class="small nowrap" title={a.capabilities.join(", ")}>
                {a.accepts_remote_config && <Pill state="ok">config</Pill>}{" "}
                {a.accepts_restart && <Pill state="ok">restart</Pill>}
                {!a.accepts_remote_config && !a.accepts_restart && (
                  <span class="hint">reports only</span>
                )}
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

function Health({ a }: { a: OpAMPAgent }): JSX.Element {
  // Components with an error first; a long list starts closed.
  const comps = [...(a.components ?? [])].sort((x, y) => Number(x.healthy) - Number(y.healthy));
  const bad = comps.filter((c) => !c.healthy).length;
  return (
    <>
      <div class="section-title">Health</div>
      {a.health ? (
        <div class="kv">
          <span>Status</span>
          <span>{orDash(a.health.status)}</span>
          <span>Last error</span>
          <span>{orDash(a.health.last_error)}</span>
          <span>Started</span>
          <span>{a.health.start_time ? fmtTime(a.health.start_time) : "–"}</span>
        </div>
      ) : (
        <div class="hint">The agent does not report its health.</div>
      )}
      {comps.length > 0 && (
        <details open={comps.length <= 8 || bad > 0}>
          <summary class="hint">
            {comps.length} components{bad > 0 ? `, ${String(bad)} with an error` : ", all ok"}
          </summary>
          <table class="small">
            <tbody>
              {comps.map((c) => (
                <tr key={c.name}>
                  <td>
                    <Pill state={c.healthy ? "ok" : "error"}>{c.healthy ? "ok" : "error"}</Pill>
                  </td>
                  <td>
                    <span class="mono">{c.name}</span>
                    <div class="hint">{c.last_error ?? c.status}</div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </details>
      )}
    </>
  );
}

// useLint gets the Collector lint marks of a config, as you type.
function useLint(text: string): Mark[] {
  const [marks, setMarks] = useState<Mark[]>([]);
  const src = useDebounced(text, 300);
  useEffect(() => {
    let stale = false;
    api<{ diagnostics: Mark[] }>("/lint/collector", { method: "POST", body: { config: src } })
      .then((r) => {
        if (!stale) {
          setMarks(r.diagnostics);
        }
      })
      .catch(() => {
        // The lint is a help only: no lint, no marks.
      });
    return () => {
      stale = true;
    };
  }, [src]);
  return marks;
}

function RemoteConfig(props: { a: OpAMPAgent; reload: () => void }): JSX.Element {
  const { a, reload } = props;
  const [text, setText] = useState(() => a.remote_config ?? a.effective_config?.[0]?.body ?? "");
  const [err, setErr] = useState<string | null>(null);
  const marks = useLint(text);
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
      <div class="hint">Status: {remoteText(a)}</div>
      {a.accepts_remote_config ? (
        <>
          <div class="hint">The agent replaces its config with this text. {counts(marks)}</div>
          <LintEditor lang="yaml" value={text} onInput={setText} marks={marks} />
          <div class="inline">
            <button class="primary" onClick={() => void apply()}>
              Apply
            </button>
            <ErrorBanner text={err} />
          </div>
        </>
      ) : (
        <div class="hint">
          The agent does not accept remote configs (no AcceptsRemoteConfig capability). Run the
          Collector under the OpAMP supervisor to manage its config.
        </div>
      )}
    </>
  );
}

function Restart(props: { a: OpAMPAgent; reload: () => void }): JSX.Element | null {
  const { a, reload } = props;
  const [err, setErr] = useState<string | null>(null);
  if (!a.accepts_restart) {
    return null;
  }
  const restart = async (): Promise<void> => {
    if (!confirm(`Restart ${a.name || a.id}?`)) {
      return;
    }
    try {
      await api(`/opamp/agents/${encodeURIComponent(a.id)}/restart`, { method: "POST" });
      setErr(null);
      reload();
    } catch (e) {
      setErr(message(e));
    }
  };
  return (
    <div class="inline">
      <button class="danger" onClick={() => void restart()}>
        Restart
      </button>
      {a.restart_pending && <span class="hint">Restart waits for the next poll of the agent.</span>}
      <ErrorBanner text={err} />
    </div>
  );
}

export function AgentDetail(props: { id: string; live: boolean }): JSX.Element {
  const { id, live } = props;
  const [a, err, reload] = usePoll(
    () => api<OpAMPAgent>(`/opamp/agents/${encodeURIComponent(id)}`),
    [id],
    3000,
    live,
  );
  if (!a) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const [state, text] = healthPill(a);
  const files = a.effective_config ?? [];
  return (
    <div class="card detail">
      <div class="head">
        <h3>
          {a.name || "agent"} {a.version}
        </h3>
        <Pill state={state}>{text}</Pill>
      </div>
      <div class="kv">
        <span>Instance id</span>
        <span>{a.id}</span>
        <span>Transport</span>
        <span>
          {orDash(a.transport)} from {orDash(a.remote_address)}
        </span>
        <span>Connected</span>
        <span>{fmtTime(a.connected_at)}</span>
        <span>Messages</span>
        <span>{fmtNum(a.messages)}</span>
        <span>Capabilities</span>
        <span style={{ wordBreak: "normal" }}>{a.capabilities.join(", ")}</span>
      </div>
      <Restart a={a} reload={reload} />
      <div class="section-title">Identifying attributes</div>
      <Attrs list={a.identifying_attributes} />
      <div class="section-title">Other attributes</div>
      <Attrs list={a.non_identifying_attributes} />
      <Health a={a} />
      <div class="section-title">Effective config</div>
      {files.length === 0 ? (
        <div class="hint">The agent does not report its config.</div>
      ) : (
        files.map((f) => (
          <div key={f.name}>
            {files.length > 1 && <div class="hint mono">{f.name || "(main)"}</div>}
            <Code lang="yaml" class="json tall" label="Effective config" text={f.body} />
          </div>
        ))
      )}
      <RemoteConfig key={a.id} a={a} reload={reload} />
    </div>
  );
}

function Off(): JSX.Element {
  return (
    <div class="card stack">
      <h3>Agents (OpAMP)</h3>
      <div class="hint">
        The OpAMP server is off. Set <span class="mono">opamp.listen</span> (for example :4320) in
        the config file, then point the opamp extension of a Collector, or the OpAMP supervisor, to
        ws://&lt;proxy&gt;:4320/v1/opamp. See docs/opamp.md.
      </div>
    </div>
  );
}

export function Agents(props: { live: boolean }): JSX.Element {
  const [sel, setSel] = useState<string | undefined>();
  const [rep, err] = usePoll(() => api<OpAMPAgents>("/opamp/agents"), [], 3000, props.live);
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  if (!rep.enabled) {
    return <Off />;
  }
  const up = rep.agents.filter((a) => a.connected).length;
  const list = (
    <div class="card flush">
      <div class="head">
        <h3>
          Agents (OpAMP) · {up} connected · {rep.agents.length - up} offline · server on{" "}
          {rep.address}
        </h3>
      </div>
      {rep.agents.length === 0 ? (
        <div class="empty">
          No agents yet. Point the opamp extension of a Collector to ws://&lt;proxy&gt;:
          {rep.address?.split(":").pop()}/v1/opamp.
        </div>
      ) : (
        <AgentTable
          agents={rep.agents}
          sel={sel}
          onOpen={(id) => {
            setSel(id === sel ? undefined : id);
          }}
        />
      )}
    </div>
  );
  if (!sel) {
    return list;
  }
  return (
    <div class="split">
      {list}
      <AgentDetail key={sel} id={sel} live={props.live} />
    </div>
  );
}

// OpAMPCard is the state of the OpAMP server on the Settings page.
export function OpAMPCard(props: { live: boolean }): JSX.Element | null {
  const [rep] = usePoll(() => api<OpAMPAgents>("/opamp/agents"), [], 5000, props.live);
  if (!rep) {
    return null;
  }
  const up = rep.agents.filter((a) => a.connected).length;
  return (
    <div class="card">
      <div class="head">
        <h3>OpAMP server</h3>
        {rep.enabled ? (
          <Pill state="ok">listening on {rep.address}</Pill>
        ) : (
          <Pill state="disabled">off</Pill>
        )}
      </div>
      {rep.enabled ? (
        <div class="hint">
          {up} agents connected. The address, the tokens and TLS come only from the config file.{" "}
          <a href="#/agents">Open the agents</a>
        </div>
      ) : (
        <div class="empty">
          Not in the config file. To use it, set <code>opamp.listen</code> (for example{" "}
          <code>0.0.0.0:4320</code>) and restart the proxy.
        </div>
      )}
    </div>
  );
}
