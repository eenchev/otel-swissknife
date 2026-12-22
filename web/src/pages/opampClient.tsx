// OpAMPClientCard shows the connection to the OpAMP server that manages a
// part of the config, and the last config that it sent.
import type { JSX } from "preact";

import { Help } from "../components/popover";
import { ErrorBanner, Pill } from "../components/ui";
import { api } from "../lib/api";
import { fmtTime } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { OpAMPClient } from "../lib/opampTypes";

const STATES: Record<string, string> = { applied: "ok", applying: "idle", failed: "error" };

function LastConfig({ c }: { c: OpAMPClient }): JSX.Element {
  if (c.config_status === "unset") {
    return <span>none yet: the config file applies</span>;
  }
  return (
    <span>
      <Pill state={STATES[c.config_status] ?? "disabled"}>{c.config_status}</Pill>{" "}
      {c.config_time && fmtTime(c.config_time)}
    </span>
  );
}

export function OpAMPClientCard({ live }: { live: boolean }): JSX.Element | null {
  const [c] = usePoll(() => api<OpAMPClient>("/opamp/client"), [], 5000, live);
  if (!c?.enabled) {
    return null;
  }
  const managed = c.managed ?? [];
  return (
    <div class="card">
      <div class="head">
        <h2>
          OpAMP client
          <Help doc="opamp-client.md">
            An OpAMP server can send a part of the config. The sections that it manages are
            read-only here. The config file sets the address of the server and the credentials.
          </Help>
        </h2>
        <Pill state={c.connected ? "ok" : "error"}>
          {c.connected ? "connected" : "not connected"}
        </Pill>
      </div>
      <div class="kv">
        <span>Server</span>
        <span class="mono wrap-anywhere">{c.endpoint}</span>
        <span>Agent id</span>
        <span class="mono wrap-anywhere">{c.instance_uid}</span>
        <span>Last config</span>
        <LastConfig c={c} />
        <span>Managed sections</span>
        <span class="mono wrap-anywhere">{managed.join(", ") || "none"}</span>
      </div>
      {c.config_error && (
        <ErrorBanner text={`The config is not applied, nothing changed: ${c.config_error}`} />
      )}
      {!c.connected && c.error && <ErrorBanner text={c.error} />}
    </div>
  );
}
