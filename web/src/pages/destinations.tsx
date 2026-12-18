import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ConnTestResult, useConnTest } from "../components/connTest";
import { DestHistTable } from "../components/destHist";
import { More } from "../components/popover";
import { DestTable } from "../components/tables";
import { ErrorBanner, Loading, Seg } from "../components/ui";
import { api, message } from "../lib/api";
import { usePoll } from "../lib/hooks";
import type { DestConfig, DestStatus } from "../lib/types";
import { DestBatches } from "./destBatches";
import { DestForm } from "./destForm";
import { UnsavedBanner } from "./settings";

const MODES = [
  ["primary", "primary"],
  ["async", "async"],
] as const;

const MODE_HINT: Record<string, string> = {
  primary:
    "Clients wait for the primary destination and get its answer (errors, partial success, back-pressure). Other destinations get a copy in the background.",
  async: "Clients get OK as soon as the request is queued. Backend errors are only visible here.",
};

// Actions are the row actions of a destination: Edit, and a "⋯" menu for
// the rest, so that the row never wraps.
export function Actions(props: {
  d: DestStatus;
  run: (fn: () => Promise<unknown>) => void;
  onEdit: () => void;
  onTest: () => void;
  onBatches: () => void;
}): JSX.Element {
  const name = props.d.config.name;
  const toggle = props.d.config.disabled ? "enable" : "disable";
  return (
    <div class="inline actions">
      <button onClick={props.onEdit}>Edit</button>
      <More
        actions={[
          {
            label: props.d.config.disabled ? "Enable" : "Disable",
            onClick: () => {
              props.run(() => api(`/destinations/${name}/${toggle}`, { method: "POST" }));
            },
          },
          {
            label: "Test",
            title: "Check DNS, TCP, TLS and the OTLP or Kafka credentials",
            onClick: props.onTest,
          },
          props.d.config.batch?.enabled && {
            label: "Batches",
            title: "The recent batches and the backend's answer to each",
            onClick: props.onBatches,
          },
          {
            label: "Remove",
            danger: true,
            onClick: () => {
              if (confirm("Remove destination " + name + "?")) {
                props.run(() => api(`/destinations/${name}`, { method: "DELETE" }));
              }
            },
          },
        ]}
      />
    </div>
  );
}

function ModeCard({
  mode,
  onChange,
}: {
  mode: string;
  onChange: (m: string) => void;
}): JSX.Element {
  return (
    <div class="card">
      <div class="spread">
        <div>
          <h3>Response to clients</h3>
          <div class="hint">{MODE_HINT[mode]}</div>
        </div>
        <Seg options={MODES} value={mode} onChange={onChange} />
      </div>
    </div>
  );
}

function DestCard(props: {
  dests: DestStatus[];
  onAdd: () => void;
  actions: (d: DestStatus) => JSX.Element;
}): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>Destinations</h2>
        <button class="primary" onClick={props.onAdd}>
          + Add black hole
        </button>
      </div>
      <DestTable dests={props.dests} actions={props.actions} />
    </div>
  );
}

export function Destinations({ live }: { live: boolean }): JSX.Element {
  const [data, err, reload] = usePoll(
    () => api<{ mode: "primary" | "async"; destinations: DestStatus[] }>("/destinations"),
    [],
    2000,
    live,
  );
  const [editing, setEditing] = useState<null | "new" | DestConfig>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const [batches, setBatches] = useState<string | null>(null);
  const conn = useConnTest();
  const run = (fn: () => Promise<unknown>): void => {
    setMsg(null);
    fn().then(reload, (e: unknown) => {
      setMsg(message(e));
    });
  };
  if (!data) {
    return <Loading />;
  }
  return (
    <div class="stack">
      <ErrorBanner text={err} />
      <ErrorBanner text={msg} />
      <UnsavedBanner live={live} />
      <ModeCard
        mode={data.mode}
        onChange={(m) => {
          run(() => api("/settings", { method: "PUT", body: { response_mode: m } }));
        }}
      />
      <DestCard
        dests={data.destinations}
        onAdd={() => {
          setEditing("new");
        }}
        actions={(d) => (
          <Actions
            d={d}
            run={run}
            onEdit={() => {
              setEditing(d.config);
            }}
            onTest={() => {
              conn.test(d.config.name);
            }}
            onBatches={() => {
              setBatches(d.config.name);
            }}
          />
        )}
      />
      <ErrorBanner text={conn.error} />
      {conn.report && <ConnTestResult report={conn.report} onClose={conn.clear} />}
      {batches && (
        <DestBatches
          name={batches}
          onClose={() => {
            setBatches(null);
          }}
        />
      )}
      <DestHistTable dests={data.destinations} />
      {editing && (
        <DestForm
          spec={editing === "new" ? null : editing}
          onClose={() => {
            setEditing(null);
          }}
          onSaved={() => {
            setEditing(null);
            reload();
          }}
        />
      )}
    </div>
  );
}
