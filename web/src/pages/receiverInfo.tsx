// The receiver cards of the Settings page: the form, the titles and the
// paths of the OTLP/HTTP receiver.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { inputValue } from "../lib/hooks";
import type { ReceiverStatus } from "../lib/types";
import { FROM_FILE } from "./kafkaFields";

export function HTTPPaths(): JSX.Element {
  return (
    <div class="hint" style={{ marginTop: "8px" }}>
      Paths: /v1/traces, /v1/metrics, /v1/logs, /v1development/profiles · protobuf or JSON · gzip
      <br />
      Bridges to OTLP: Zipkin v2 JSON /api/v2/spans · Jaeger Thrift /api/traces · Prometheus remote
      write /api/v1/write
    </div>
  );
}

export const RECEIVERS: Record<string, { title: string; placeholder: string }> = {
  grpc: { title: "OTLP/gRPC receiver (also Jaeger gRPC)", placeholder: "0.0.0.0:4317" },
  http: { title: "OTLP/HTTP receiver", placeholder: "0.0.0.0:4318" },
  arrow: { title: "OTel Arrow receiver (also OTLP/gRPC)", placeholder: "0.0.0.0:4319" },
  jaeger_compact: { title: "Jaeger agent UDP, compact Thrift", placeholder: "0.0.0.0:6831" },
  jaeger_binary: { title: "Jaeger agent UDP, binary Thrift", placeholder: "0.0.0.0:6832" },
};

export function ReceiverCard({
  r,
  onDone,
}: {
  r: ReceiverStatus;
  onDone: () => void;
}): JSX.Element {
  const [max, setMax] = useState(String(r.config.max_request_mib));
  const [streams, setStreams] = useState(String(r.config.max_streams ?? ""));
  const [error, setError] = useState<string | null>(null);
  const apply = (disabled: boolean): void => {
    setError(null);
    const body = {
      listen: r.config.listen,
      max_request_mib: Number(max),
      max_streams: r.kind === "arrow" ? Number(streams) : undefined,
      disabled,
    };
    api(`/receivers/${r.kind}`, { method: "PUT", body }).then(onDone, (e: unknown) => {
      setError(message(e));
      onDone();
    });
  };
  const udp = r.kind.startsWith("jaeger_");
  const info = RECEIVERS[r.kind] ?? { title: r.kind, placeholder: "" };
  return (
    <div class="card">
      <div class="head">
        <h3>{info.title}</h3>
        {r.running ? (
          <Pill state="ok">listening on {r.address}</Pill>
        ) : (
          <Pill state={r.error ? "error" : "disabled"}>{r.error ? "error" : "off"}</Pill>
        )}
      </div>
      {!r.config.listen ? (
        <div class="empty">
          Not in the config file. To use it, set <code>receivers.{r.kind}.listen</code> (for example{" "}
          <code>{info.placeholder}</code>) and reload the config.
        </div>
      ) : (
        <ReceiverForm
          r={r}
          udp={udp}
          max={max}
          setMax={setMax}
          error={error}
          apply={apply}
          streams={r.kind === "arrow" ? { value: streams, set: setStreams } : undefined}
        />
      )}
      {r.kind === "http" && <HTTPPaths />}
    </div>
  );
}

function ReceiverForm(props: {
  r: ReceiverStatus;
  udp: boolean;
  max: string;
  setMax: (v: string) => void;
  error: string | null;
  apply: (disabled: boolean) => void;
  streams?: { value: string; set: (v: string) => void };
}): JSX.Element {
  const { r, udp, max, setMax, error, apply, streams } = props;
  return (
    <>
      <div class="form-grid">
        <label class="field">
          Listen address
          <input class="mono" value={r.config.listen} disabled title={FROM_FILE} />
        </label>
        <label class="field" hidden={udp}>
          Max request (MiB)
          <input
            type="number"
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
      <div class="hint">{FROM_FILE}</div>
      {(error ?? r.error) && (
        <div class="banner error" style={{ marginTop: "10px" }}>
          {error ?? r.error}
        </div>
      )}
      <div class="inline" style={{ marginTop: "12px" }}>
        <button
          class="primary"
          onClick={() => {
            apply(false);
          }}
        >
          {r.running ? "Apply & restart" : "Start"}
        </button>
        {r.running && (
          <button
            onClick={() => {
              apply(true);
            }}
          >
            Stop
          </button>
        )}
      </div>
    </>
  );
}
