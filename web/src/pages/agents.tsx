// Agents: the OpenTelemetry Collectors and SDKs that connect to the
// proxy's OpAMP server, with their health and config, a remote-config
// editor and a restart button.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help, Lock } from "../components/popover";
import { Code } from "../components/code";
import { DetailPane } from "../components/detailPane";
import { ErrorBanner, Loading, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ago, fmtNum, fmtTime, orDash } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { OpAMPAgent, OpAMPAgents, OpAMPAttribute } from "../lib/opampTypes";
import { OFFLINE, RemoteConfig } from "./agentRemote";

// healthPill is the state and the text of an agent's health pill. An agent
// without the ReportsHealth capability is not a problem: its pill is grey.
export function healthPill(a: OpAMPAgent): [string, string] {
  if (!a.connected) {
    return ["disabled", "offline"];
  }
  if (!a.health) {
    return a.capabilities.includes("ReportsHealth")
      ? ["idle", "no health yet"]
      : ["disabled", "no health data"];
  }
  return a.health.healthy ? ["ok", "healthy"] : ["error", "unhealthy"];
}

// caps is what the proxy can send to the agent, as [pill class, label]
// pairs: one colour per value.
export function caps(a: OpAMPAgent): [string, string][] {
  const out: [string, string][] = [];
  if (a.accepts_remote_config) {
    out.push(["cap config", "config"]);
  }
  if (a.accepts_restart) {
    out.push(["cap warn", "restart"]);
  }
  return out.length > 0 ? out : [["cap disabled", "reports"]];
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
          <th class="narrow-hide">Version</th>
          <th class="narrow-hide">Host</th>
          <th>Last seen</th>
          <th class="narrow-hide">Capabilities</th>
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
              <td class="small narrow-hide">{orDash(a.version)}</td>
              <td class="small trunc host narrow-hide" title={a.host}>
                {orDash(a.host)}
              </td>
              <td class="small hint">{ago(a.last_seen)}</td>
              <td
                class={a.connected ? "small narrow-hide" : "small narrow-hide hint"}
                title={a.capabilities.join(", ")}
              >
                <span class="inline caps">
                  {caps(a).map(([cls, label]) => (
                    <Pill key={label} state={cls}>
                      {label}
                    </Pill>
                  ))}
                </span>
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

function restartNote(a: OpAMPAgent, sent: string | null): string | null {
  if (!a.connected) {
    return OFFLINE;
  }
  if (a.restart_pending) {
    return "The restart waits for the next poll of the agent.";
  }
  return sent ? `Restart sent at ${sent}.` : null;
}

// AgentHead shows the name, the health pill and the Restart button in one row,
// with the restart note and error below it.
function AgentHead(props: { a: OpAMPAgent; reload: () => void }): JSX.Element {
  const { a, reload } = props;
  const [err, setErr] = useState<string | null>(null);
  const [sent, setSent] = useState<string | null>(null);
  const [state, text] = healthPill(a);
  const restart = async (): Promise<void> => {
    if (!confirm(`Restart ${a.name || a.id}?`)) {
      return;
    }
    try {
      const r = await api<OpAMPAgent>(`/opamp/agents/${encodeURIComponent(a.id)}/restart`, {
        method: "POST",
      });
      setErr(null);
      setSent(r.restart_pending ? null : fmtTime(new Date().toISOString()));
      reload();
    } catch (e) {
      setErr(message(e));
    }
  };
  const note = a.accepts_restart ? restartNote(a, sent) : null;
  return (
    <>
      <div class="head">
        <h2>
          {a.name || "agent"} {a.version}
        </h2>
        <div class="inline">
          <Pill state={state}>{text}</Pill>
          {a.accepts_restart && (
            <button class="danger" disabled={!a.connected} onClick={() => void restart()}>
              Restart
            </button>
          )}
        </div>
      </div>
      {note && <div class="hint">{note}</div>}
      <ErrorBanner text={err} />
    </>
  );
}

export function AgentDetail(props: {
  id: string;
  live: boolean;
  onClose: () => void;
}): JSX.Element {
  const { id, live, onClose } = props;
  const [a, err, reload] = usePoll(
    () => api<OpAMPAgent>(`/opamp/agents/${encodeURIComponent(id)}`),
    [id],
    3000,
    live,
  );
  if (!a) {
    return (
      <DetailPane open onClose={onClose} label="Agent detail">
        {err ? <ErrorBanner text={err} /> : <Loading />}
      </DetailPane>
    );
  }
  const files = a.effective_config ?? [];
  return (
    <DetailPane open onClose={onClose} label="Agent detail">
      <AgentHead a={a} reload={reload} />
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
    </DetailPane>
  );
}

function Off(): JSX.Element {
  return (
    <div class="card stack">
      <h2>
        Agents (OpAMP)
        <Help doc="opamp.md">
          Set <span class="mono">opamp.listen</span> (for example :4320) in the config file, then
          point the opamp extension of a Collector, or the OpAMP supervisor, to
          ws://&lt;proxy&gt;:4320/v1/opamp.
        </Help>
      </h2>
      <div class="empty">The OpAMP server is off.</div>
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
        <h2>
          Agents (OpAMP) · {up} connected · {rep.agents.length - up} offline · server on{" "}
          {rep.address}
        </h2>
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
      <AgentDetail
        key={sel}
        id={sel}
        live={props.live}
        onClose={() => {
          setSel(undefined);
        }}
      />
    </div>
  );
}

// OpAMPCard is the state of a running OpAMP server on the Settings page. The
// Settings page lists a server that is off with the other receivers that are
// off.
export function OpAMPCard({ rep }: { rep: OpAMPAgents }): JSX.Element {
  const up = rep.agents.filter((a) => a.connected).length;
  return (
    <div class="card">
      <div class="head">
        <h2>
          OpAMP server
          <Lock />
        </h2>
        <Pill state="ok" title={rep.address}>
          listening
        </Pill>
      </div>
      <div class="small">
        <span class="mono">{rep.address}</span> · {up} agents connected ·{" "}
        <a href="#/agents">Open the agents</a>
      </div>
    </div>
  );
}
