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
  const toggle = props.d.config.disabled ? "enable" : "disable";
  if (onMain()) {
    // Main changes nothing; Test and Batches run on the ingestor.
    return (
      <div class="inline actions">
        <button
          onClick={props.onTest}
          title="Check DNS, TCP, TLS and the credentials from the ingestor"
        >
          Test
        </button>
        {props.d.config.batch?.enabled && <button onClick={props.onBatches}>Batches</button>}
      </div>
    );
  }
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
              void askConfirm({
                title: `Remove destination ${name}?`,
                ok: "Remove",
                danger: true,
              }).then((yes) => {
                if (yes) {
                  props.run(() => api(`/destinations/${name}`, { method: "DELETE" }));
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
        <h2 class="lead">Destinations</h2>
        <span class="head-tools">
          <fieldset class="plain" disabled={onMain()}>
            <ResponseMode mode={props.mode} onChange={props.onMode} />
          </fieldset>
        </span>
        {!onMain() && <HeadAction icon="add" label="Add black hole" onClick={props.onAdd} />}
      </div>
      <DestTable dests={props.dests} actions={props.actions} />
    </div>
  );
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
      <fieldset class="plain" disabled={onMain()}>
        <LimitsForm />
      </fieldset>
    </div>
  );
}
