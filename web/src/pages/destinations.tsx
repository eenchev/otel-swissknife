import type { JSX } from "preact";
import { askConfirm } from "../components/dialog";
import { useState } from "preact/hooks";

import { ConnTestResult, useConnTest } from "../components/connTest";
import { LimitsForm } from "./limitsForm";
import { DestHistTable } from "../components/destHist";
import { More } from "../components/popover";
import { DestTable } from "../components/tables";
import { ErrorBanner, HeadAction, Loading } from "../components/ui";
import { ofIngestor, onMain } from "../lib/features";
import { api, message } from "../lib/api";
import { usePoll } from "../lib/hooks";
import type { DestConfig, DestStatus } from "../lib/types";
import { OverrideState } from "./clusterPublish";
import { DestBatches } from "./destBatches";
import { DestForm } from "./destForm";
import { type Mode, ResponseMode } from "./responseMode";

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
  const toggle = props.d.config.enabled === false ? "enable" : "disable";
  return (
    <div class="inline actions">
      <button onClick={props.onEdit}>Edit</button>
      <More
        actions={[
          {
            label: props.d.config.enabled === false ? "Enable" : "Disable",
            onClick: () => {
              props.run(() =>
                api(ofIngestor(`/destinations/${encodeURIComponent(name)}/${toggle}`), {
                  method: "POST",
                }),
              );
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
          // Main can remove only what it can add. The API tells the rest.
          (!onMain() || props.d.config.type === "blackhole") && {
            label: "Remove",
            danger: true,
            onClick: () => {
              void askConfirm({
                title: `Remove destination ${name}?`,
                ok: "Remove",
                danger: true,
              }).then((yes) => {
                if (yes) {
                  props.run(() =>
                    api(ofIngestor(`/destinations/${encodeURIComponent(name)}`), {
                      method: "DELETE",
                    }),
                  );
                }
              });
            },
          },
        ]}
      />
    </div>
  );
}

function DestCard(props: {
  dests: DestStatus[];
  mode: Mode;
  onMode: (m: Mode) => void;
  onAdd: () => void;
  actions: (d: DestStatus) => JSX.Element;
}): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>Destinations</h2>
        <span class="head-tools">
          <ResponseMode mode={props.mode} onChange={props.onMode} />
        </span>
        <HeadAction icon="add" label="Add black hole" onClick={props.onAdd} />
      </div>
      <DestTable dests={props.dests} actions={props.actions} />
    </div>
  );
}

// useChange runs the changes of the page: msg is the last error, and saved
// counts the changes.
function useChange(reload: () => void): {
  saved: number;
  msg: string | null;
  done: () => void;
  run: (fn: () => Promise<unknown>) => void;
} {
  const [saved, setSaved] = useState(0);
  const [msg, setMsg] = useState<string | null>(null);
  const done = (): void => {
    setSaved((n) => n + 1);
    reload();
  };
  const run = (fn: () => Promise<unknown>): void => {
    setMsg(null);
    fn().then(done, (e: unknown) => {
      setMsg(message(e));
    });
  };
  return { saved, msg, done, run };
}

export function Destinations({ live }: { live: boolean }): JSX.Element {
  const [data, err, reload] = usePoll(
    () =>
      api<{ mode: "primary" | "async"; destinations: DestStatus[] }>(ofIngestor("/destinations")),
    [],
    2000,
    live,
  );
  const [editing, setEditing] = useState<null | "new" | DestConfig>(null);
  const { saved, msg, done, run } = useChange(reload);
  const [batches, setBatches] = useState<string | null>(null);
  const conn = useConnTest();
  if (!data) {
    return <Loading />;
  }
  return (
    <div class="stack">
      <ErrorBanner text={err} />
      <ErrorBanner text={msg} />
      <OverrideState saved={saved} />
      <DestCard
        dests={data.destinations}
        mode={data.mode}
        onMode={(m) => {
          run(() => api("/settings", { method: "PUT", body: { response_mode: m } }));
        }}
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
      {/* Right under the table, so Add and Edit open the form in view. */}
      {editing && (
        <DestForm
          key={editing === "new" ? "" : editing.name} // another destination: a new form
          spec={editing === "new" ? null : editing}
          onClose={() => {
            setEditing(null);
          }}
          onSaved={() => {
            setEditing(null);
            done();
          }}
        />
      )}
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
      <LimitsForm />
    </div>
  );
}
