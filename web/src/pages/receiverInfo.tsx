// The receiver cards of the Settings page: the form, the titles and the
// paths of the OTLP/HTTP receiver.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help, Lock } from "../components/popover";
import { Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ofIngestor } from "../lib/features";
import { inputValue } from "../lib/hooks";
import type { ReceiverStatus } from "../lib/types";
import { FROM_FILE } from "./kafkaFields";
import { SecurityLine, useCORS } from "./receiverSecurity";

// HTTPPaths is the ⓘ popup of the OTLP/HTTP receiver: its paths and bridges.
export function HTTPPaths(): JSX.Element {
  return (
    <Help doc="protocol-bridges.md">
      Paths: /v1/traces, /v1/metrics, /v1/logs, /v1development/profiles · protobuf or JSON · gzip
      <br />
      Bridges to OTLP: Zipkin v2 JSON /api/v2/spans · Jaeger Thrift /api/traces · Prometheus remote
      write /api/v1/write
    </Help>
  );
}

export const RECEIVERS: Record<string, { title: string; placeholder: string }> = {
  grpc: { title: "OTLP/gRPC receiver (also Jaeger gRPC)", placeholder: "0.0.0.0:4317" },
  http: { title: "OTLP/HTTP receiver", placeholder: "0.0.0.0:4318" },
  arrow: { title: "OTel Arrow receiver (also OTLP/gRPC)", placeholder: "0.0.0.0:4319" },
  jaeger_compact: { title: "Jaeger agent UDP, compact Thrift", placeholder: "0.0.0.0:6831" },
  jaeger_binary: { title: "Jaeger agent UDP, binary Thrift", placeholder: "0.0.0.0:6832" },
};

/** A receiver that the config file has. The others are in OffReceivers. */
export function configured(r: ReceiverStatus): boolean {
  return r.kind === "kafka" ? Boolean(r.kafka) : Boolean(r.config.listen);
}

/** How to turn on a receiver or the OpAMP server that is not in the config. */
export interface OffItem {
  title: string;
  setting: string;
  then: string;
}

export function offItem(kind: string): OffItem {
  if (kind === "kafka") {
    return { title: "Kafka consumer", setting: "receivers.kafka", then: "reload the config" };
  }
  if (kind === "opamp") {
    return {
      title: "OpAMP server",
      setting: "opamp.server.listen: 0.0.0.0:4320",
      then: "restart the proxy",
    };
  }
  const info = RECEIVERS[kind] ?? { title: kind, placeholder: "" };
  return {
    title: info.title,
    setting: `receivers.${kind}.listen: ${info.placeholder}`,
    then: "reload the config",
  };
}

// OffReceivers lists what the config file does not turn on, in a closed
// section: features that are off stay out of sight.
export function OffReceivers({ kinds }: { kinds: string[] }): JSX.Element | null {
  if (kinds.length === 0) {
    return null;
  }
  return (
    <details class="card flush off-list">
      <summary class="head">
        <h2>Off in the config file ({kinds.length})</h2>
      </summary>
      <p class="hint">To use one, add its setting to the config file.</p>
      <table>
        <tbody>
          {kinds.map((k) => {
            const o = offItem(k);
            return (
              <tr key={k}>
                <td>{o.title}</td>
                <td>
                  <code>{o.setting}</code>
                </td>
                <td class="hint">then {o.then}</td>
                <td class="num">
                  <Pill state="disabled">off</Pill>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </details>
  );
}

export function ReceiverCard({
  r,
  onDone,
  onCancel,
}: {
  r: ReceiverStatus;
  onDone: () => void;
  onCancel?: () => void;
}): JSX.Element {
  const [max, setMax] = useState(r.config.max_request_size);
  const [streams, setStreams] = useState(String(r.config.max_streams ?? ""));
  const [error, setError] = useState<string | null>(null);
  const cors = useCORS(r.config.cors);
  const apply = (enabled: boolean): void => {
    setError(null);
    const body = {
      listen: r.config.listen,
      max_request_size: max.trim(),
      max_streams: r.kind === "arrow" ? Number(streams) : undefined,
      cors: r.kind === "http" ? cors.body() : undefined,
      enabled,
    };
    api(ofIngestor(`/receivers/${r.kind}`), { method: "PUT", body }).then(onDone, (e: unknown) => {
      setError(message(e)); // the form stays open, to show it
    });
  };
  const udp = r.kind.startsWith("jaeger_");
  const info = RECEIVERS[r.kind] ?? { title: r.kind, placeholder: "" };
  return (
    <div class="card">
      <div class="head">
        <h2>
          {info.title}
          {r.kind === "http" && <HTTPPaths />}
        </h2>
        {r.running ? (
          <Pill state="ok" title={r.address}>
            listening
          </Pill>
        ) : (
          <Pill state={r.error ? "error" : "disabled"}>{r.error ? "error" : "stopped"}</Pill>
        )}
      </div>
      <ReceiverForm
        r={r}
        udp={udp}
        max={max}
        setMax={setMax}
        error={error}
        apply={apply}
        streams={r.kind === "arrow" ? { value: streams, set: setStreams } : undefined}
        extra={r.kind === "http" ? cors.fields : undefined}
        onCancel={onCancel}
      />
    </div>
  );
}

function ReceiverForm(props: {
  r: ReceiverStatus;
  udp: boolean;
  max: string;
  setMax: (v: string) => void;
  error: string | null;
  apply: (enabled: boolean) => void;
  streams?: { value: string; set: (v: string) => void };
  extra?: JSX.Element;
  onCancel?: () => void;
}): JSX.Element {
  const { r, udp, max, setMax, error, apply, streams } = props;
  return (
    <>
      <SecurityLine r={r} udp={udp} />
      <div class="form-grid">
        <label class="field">
          <span>
            Listen address
            <Lock />
          </span>
          <input class="mono" value={r.config.listen} disabled title={FROM_FILE} />
        </label>
        <label class="field" hidden={udp}>
          Max request size
          <input
            placeholder="16MiB"
            value={max}
            onInput={(e) => {
              setMax(inputValue(e));
            }}
          />
        </label>
        {streams && (
          <label class="field" title="Each stream can use up to 70 MiB. -1: no limit.">
            Max open streams
            <input
              type="number"
              value={streams.value}
              onInput={(e) => {
                streams.set(inputValue(e));
              }}
            />
          </label>
        )}
      </div>
      {(error ?? r.error) && <div class="banner error mt-3">{error ?? r.error}</div>}
      {props.extra}
      <div class="inline card-actions">
        <button
          class="primary"
          onClick={() => {
            apply(true);
          }}
        >
          {r.running ? "Apply" : "Start"}
        </button>
        {props.onCancel && (
          <button class="ghost" onClick={props.onCancel}>
            Cancel
          </button>
        )}
      </div>
    </>
  );
}
