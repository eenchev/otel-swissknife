// ReceiverSummary is a receiver as a short card: its state and key
// settings, with Edit as the main action and Stop or Start in the ⋯ menu.
// Edit opens the full form (ReceiverCard, KafkaReceiverCard).
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { More } from "../components/popover";
import { ErrorBanner, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ofIngestor } from "../lib/features";
import type { ReceiverStatus } from "../lib/types";
import { cleanKafka } from "./kafkaFields";
import { RECEIVERS } from "./receiverInfo";

/** summaryRows are the key settings of a receiver, as label and value. */
export function summaryRows(r: ReceiverStatus): [string, string][] {
  if (r.kind === "kafka") {
    const k = r.kafka;
    if (!k) {
      return [];
    }
    const topics = Object.values(k.topics).filter(Boolean).join(", ");
    return [
      ["Brokers", k.brokers.join(", ")],
      ["Topics", topics || "–"],
      ["Group", k.group_id],
    ];
  }
  const rows: [string, string][] = [["Listen", r.config.listen]];
  if (!r.kind.startsWith("jaeger_")) {
    rows.push(["Max request", `${String(r.config.max_request_mib)} MiB`]);
  }
  if (r.kind === "arrow" && r.config.max_streams !== undefined) {
    rows.push([
      "Max streams",
      r.config.max_streams < 0 ? "no limit" : String(r.config.max_streams),
    ]);
  }
  const origins = r.config.cors?.allowed_origins ?? [];
  if (origins.length) {
    rows.push(["CORS", origins.join(", ")]);
  }
  return rows;
}

// toggleBody is the PUT body that stops or starts a receiver with its settings.
function toggleBody(r: ReceiverStatus, disabled: boolean): unknown {
  if (r.kind === "kafka" && r.kafka) {
    return { ...cleanKafka(r.kafka), disabled };
  }
  return { ...r.config, disabled };
}

function StatePill({ r }: { r: ReceiverStatus }): JSX.Element {
  if (r.running) {
    return (
      <Pill state={r.error ? "warn" : "ok"} title={r.address}>
        {r.kind === "kafka" ? "consuming" : "listening"}
      </Pill>
    );
  }
  return <Pill state={r.error ? "error" : "disabled"}>{r.error ? "error" : "stopped"}</Pill>;
}

export function ReceiverSummary(props: {
  r: ReceiverStatus;
  title: JSX.Element | string;
  onEdit: () => void;
  onDone: () => void;
}): JSX.Element {
  const { r } = props;
  const [error, setError] = useState<string | null>(null);
  const toggle = (disabled: boolean): void => {
    setError(null);
    api(ofIngestor(`/receivers/${r.kind}`), { method: "PUT", body: toggleBody(r, disabled) }).then(
      props.onDone,
      (e: unknown) => {
        setError(message(e));
      },
    );
  };
  return (
    <div class="card receiver-summary">
      <div class="head">
        <h2>{props.title}</h2>
        <StatePill r={r} />
      </div>
      <dl class="kv-rows">
        {summaryRows(r).map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd class="mono trunc" title={v}>
              {v}
            </dd>
          </div>
        ))}
      </dl>
      <ErrorBanner text={error ?? r.error ?? null} />
      <div class="inline card-actions">
        <button onClick={props.onEdit}>Edit</button>
        <More
          actions={[
            r.running
              ? {
                  label: "Stop",
                  danger: true,
                  onClick: () => {
                    toggle(true);
                  },
                }
              : {
                  label: "Start",
                  onClick: () => {
                    toggle(false);
                  },
                },
          ]}
        />
      </div>
    </div>
  );
}

/** receiverTitle is the title of a receiver card. */
export function receiverTitle(kind: string): string {
  return kind === "kafka" ? "Kafka consumer" : (RECEIVERS[kind]?.title ?? kind);
}
