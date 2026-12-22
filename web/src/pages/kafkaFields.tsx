// Kafka settings: the shared fields of the Kafka destination and the Kafka
// receiver, and the receiver's card. TLS and SASL come from the config
// file and are kept when you save.
import type { ComponentChildren, JSX } from "preact";
import { useState } from "preact/hooks";

import { Help, Lock } from "../components/popover";
import { ErrorBanner, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ofIngestor } from "../lib/features";
import { splitList } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { Kafka, KafkaReceiver, ReceiverStatus } from "../lib/types";
import { SIGNALS } from "../lib/types";
import { Select } from "../components/select";

const DEFAULT_TOPICS = {
  traces: "otlp_spans",
  metrics: "otlp_metrics",
  logs: "otlp_logs",
  profiles: "otlp_profiles",
};

export function blankKafka(): Kafka {
  return { brokers: [], topics: { ...DEFAULT_TOPICS }, encoding: "otlp_proto" };
}

// cleanKafka drops empty topics, so that signal is not sent or read.
export function cleanKafka<T extends Kafka>(k: T): T {
  const topics = Object.fromEntries(Object.entries(k.topics).filter(([, v]) => v));
  return { ...k, brokers: k.brokers.filter(Boolean), topics };
}

// FROM_FILE explains why an address cannot be edited.
export const FROM_FILE =
  "The address and the credentials come from the config file. To change them, edit the file and reload the config.";

// KafkaFields are the shared fields; children are more fields below them.
export function KafkaFields({
  k,
  set,
  children,
}: {
  k: Kafka;
  set: (k: Kafka) => void;
  children?: ComponentChildren;
}): JSX.Element {
  return (
    <>
      <div class="form-grid">
        <label class="field">
          <span>
            Brokers (comma-separated)
            <Lock />
          </span>
          <input
            class="mono"
            value={k.brokers.join(", ")}
            disabled
            title={FROM_FILE}
            onInput={(e) => {
              set({ ...k, brokers: splitList(inputValue(e), ",") });
            }}
          />
        </label>
        <label class="field">
          Encoding
          <Select
            value={k.encoding}
            options={[
              { value: "otlp_proto", label: "otlp_proto (protobuf)" },
              { value: "otlp_json", label: "otlp_json (OTLP/JSON)" },
            ]}
            onChange={(v) => {
              set({ ...k, encoding: v });
            }}
          />
        </label>
      </div>
      <div class="form-grid">
        {SIGNALS.map((s) => (
          <label key={s} class="field">
            Topic for {s}
            <input
              class="mono"
              value={k.topics[s] ?? ""}
              placeholder="(none)"
              onInput={(e) => {
                set({ ...k, topics: { ...k.topics, [s]: inputValue(e) } });
              }}
            />
          </label>
        ))}
      </div>
      {children}
    </>
  );
}

// KafkaHelp is the ⓘ popup of the Kafka receiver and the Kafka destination.
export function KafkaHelp(): JSX.Element {
  return (
    <Help doc="kafka.md">
      One OTLP export request per message, as the Collector&apos;s Kafka exporter and receiver use.
      An empty topic turns that signal off. On the receiver, a topic that starts with ^ is a regex,
      and it reads every topic that matches.
    </Help>
  );
}

export function KafkaReceiverCard({
  r,
  onDone,
  onCancel,
}: {
  r: ReceiverStatus;
  onDone: () => void;
  onCancel?: () => void;
}): JSX.Element {
  const [k, setK] = useState<KafkaReceiver | null>(() =>
    r.kafka ? structuredClone(r.kafka) : null,
  );
  const [error, setError] = useState<string | null>(null);
  const apply = (disabled: boolean): void => {
    setError(null);
    if (!k) {
      return;
    }
    api(ofIngestor("/receivers/kafka"), {
      method: "PUT",
      body: { ...cleanKafka(k), disabled },
    }).then(onDone, (e: unknown) => {
      setError(message(e));
    });
  };
  return (
    <div class="card">
      <div class="head">
        <h2>
          Kafka consumer
          <KafkaHelp />
        </h2>
        {r.running ? (
          <Pill state={r.error ? "warn" : "ok"} title={r.address}>
            consuming
          </Pill>
        ) : (
          <Pill state="disabled">off</Pill>
        )}
      </div>
      {k ? (
        <KafkaReceiverForm k={k} setK={setK} />
      ) : (
        <div class="hint">The config file has no Kafka receiver (receivers.kafka).</div>
      )}
      {k && (
        <div class="stack card-actions">
          <ErrorBanner text={error ?? r.error} />
          <div class="inline">
            <button
              class="primary"
              onClick={() => {
                apply(false);
              }}
            >
              {r.running ? "Apply" : "Start"}
            </button>
            {onCancel && (
              <button class="ghost" onClick={onCancel}>
                Cancel
              </button>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function KafkaReceiverForm({
  k,
  setK,
}: {
  k: KafkaReceiver;
  setK: (k: KafkaReceiver) => void;
}): JSX.Element {
  return (
    <div class="stack">
      <KafkaFields
        k={k}
        set={(x) => {
          setK({ ...k, ...x });
        }}
      >
        <GroupFields k={k} set={setK} />
      </KafkaFields>
    </div>
  );
}

function GroupFields({
  k,
  set,
}: {
  k: KafkaReceiver;
  set: (k: KafkaReceiver) => void;
}): JSX.Element {
  return (
    <>
      <div class="form-grid">
        <label class="field">
          Topic for all signals (the receiver finds the signal of each message)
          <input
            class="mono"
            value={k.topics.all ?? ""}
            placeholder="(none), e.g. ^otel-.*"
            onInput={(e) => {
              set({ ...k, topics: { ...k.topics, all: inputValue(e) } });
            }}
          />
        </label>
      </div>
      <div class="form-grid">
        <label class="field">
          Consumer group
          <input
            class="mono"
            value={k.group_id}
            onInput={(e) => {
              set({ ...k, group_id: inputValue(e) });
            }}
          />
        </label>
        <label class="field">
          A new group starts at
          <Select
            value={k.initial_offset}
            options={[
              { value: "latest", label: "latest (new messages only)" },
              { value: "earliest", label: "earliest (all kept messages)" },
            ]}
            onChange={(v) => {
              set({ ...k, initial_offset: v });
            }}
          />
        </label>
      </div>
    </>
  );
}
