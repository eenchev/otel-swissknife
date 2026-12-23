// Adding and editing a destination: an OTLP backend, OTel Arrow, a black hole or Kafka.
import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { ConnTestResult, useConnTest } from "../components/connTest";
import { CloseButton, ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import { ofIngestor } from "../lib/features";
import { parseHeaders, shortDuration, splitList } from "../lib/format";
import { inputValue } from "../lib/hooks";
import type { DestConfig, LoadBalance } from "../lib/types";
import { SIGNALS } from "../lib/types";
import type { LBForm } from "./otlpFields";
import { BatchFields, cleanBatch } from "./batchFields";
import { FaultFields, cleanFaults } from "./faultFields";
import { KafkaFields, KafkaHelp, blankKafka, cleanKafka } from "./kafkaFields";
import { OTLPFields, PrimaryCheck, QueueRetry } from "./otlpFields";
import { Select } from "../components/select";

function blank(): DestConfig {
  return {
    name: "",
    endpoint: "",
    protocol: "grpc",
    signals: SIGNALS.filter((s) => s !== "profiles"),
    primary: false,
    tls: { insecure: true },
    headers: {},
    forward_headers: [],
    compression: "none",
    timeout: "10s",
    queue: { size: 1000, workers: 4 },
    retry: { enabled: null },
  };
}

// cleanRetry drops empty back-off times, so the proxy uses its defaults.
export function cleanRetry(r: DestConfig["retry"]): DestConfig["retry"] {
  const out: DestConfig["retry"] = { enabled: r.enabled };
  for (const k of ["initial_interval", "max_interval", "max_elapsed_time"] as const) {
    const v = r[k]?.trim();
    if (v) {
      out[k] = v;
    }
  }
  return out;
}

function lbForm(spec: DestConfig | null): LBForm {
  const lb = spec?.load_balance;
  return {
    on: !!lb,
    routing: lb?.routing ?? "trace_id",
    dns: lb?.dns ?? "",
    dnsInterval: lb?.dns_interval ?? "",
    endpointsText: (lb?.endpoints ?? []).join("\n"),
  };
}

function headersText(spec: DestConfig | null): string {
  return Object.entries(spec?.headers ?? {})
    .map(([k, v]) => `${k}: ${v}`)
    .join("\n");
}

// toBody builds what the API takes from the form, or an error text.
export function toBody(
  f: DestConfig,
  lb: LBForm,
  headers: string,
  spec: DestConfig | null,
): DestConfig | string {
  if (f.type === "kafka") {
    const kafka = cleanKafka(f.kafka ?? blankKafka());
    if (!kafka.brokers.length) {
      return "Kafka needs at least one broker";
    }
    return {
      name: f.name,
      type: "kafka",
      enabled: f.enabled,
      signals: f.signals,
      primary: f.primary,
      timeout: f.timeout,
      queue: f.queue,
      retry: cleanRetry(f.retry),
      forward_headers:
        typeof f.forward_headers === "string"
          ? splitList(f.forward_headers, ",")
          : f.forward_headers,
      headers: parseHeaders(headers),
      kafka,
      faults: cleanFaults(f.faults),
      batch: cleanBatch(f.batch),
    } as DestConfig;
  }
  if (f.type === "blackhole") {
    return {
      name: f.name,
      type: "blackhole",
      enabled: f.enabled,
      signals: f.signals,
      primary: f.primary,
      timeout: f.timeout,
      queue: f.queue,
      retry: cleanRetry(f.retry),
      faults: cleanFaults(f.faults),
      batch: cleanBatch(f.batch),
    } as DestConfig;
  }
  const body: DestConfig = {
    ...f,
    headers: parseHeaders(headers),
    faults: cleanFaults(f.faults),
    batch: cleanBatch(f.batch),
  };
  delete body.load_balance;
  if (typeof body.forward_headers === "string") {
    body.forward_headers = splitList(body.forward_headers, ",");
  }
  if (!lb.on) {
    return body;
  }
  const balance: LoadBalance = { routing: lb.routing };
  if (lb.dns) {
    balance.dns = lb.dns;
    balance.dns_interval = lb.dnsInterval || undefined;
  } else {
    balance.endpoints = splitList(lb.endpointsText, "\n");
    if (!balance.endpoints.length) {
      return "Load balancing needs endpoints or a DNS name";
    }
  }
  body.load_balance = balance;
  if (spec?.load_balance && body.endpoint === spec.endpoint) {
    body.endpoint = "";
  }
  return body;
}

// shortTimes writes the durations of the API short: 2m, not 2m0s.
export function shortTimes(d: DestConfig): DestConfig {
  const { initial_interval: first, max_interval: max, max_elapsed_time: elapsed } = d.retry;
  return {
    ...d,
    timeout: shortDuration(d.timeout),
    retry: {
      ...d.retry,
      ...(first && { initial_interval: shortDuration(first) }),
      ...(max && { max_interval: shortDuration(max) }),
      ...(elapsed && { max_elapsed_time: shortDuration(elapsed) }),
    },
  };
}

interface Props {
  spec: DestConfig | null;
  onClose: () => void;
  onSaved: () => void;
}

export function DestForm({ spec, onClose, onSaved }: Props): JSX.Element {
  const [f, setF] = useState<DestConfig>(() =>
    spec ? shortTimes(structuredClone(spec)) : { ...blank(), type: "blackhole" },
  );
  const [lb, setLb] = useState<LBForm>(() => lbForm(spec));
  const [headers, setHeaders] = useState(() => headersText(spec));
  const [error, setError] = useState<string | null>(null);
  const conn = useConnTest();
  const set = (p: Partial<DestConfig>): void => {
    setF({ ...f, ...p });
  };
  const save = async (): Promise<void> => {
    setError(null);
    const body = toBody(f, lb, headers, spec);
    if (typeof body === "string") {
      setError(body);
      return;
    }
    try {
      const path = spec ? `/destinations/${encodeURIComponent(spec.name)}` : "/destinations";
      await api(ofIngestor(path), { method: spec ? "PUT" : "POST", body });
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  };
  return (
    <div class="card" ref={useInView()}>
      <div class="head">
        <h2>{spec ? "Edit " + spec.name : "Add a black hole"}</h2>
        <CloseButton onClick={onClose} />
      </div>
      <div class="stack">
        <NameType f={f} set={set} editing={!!spec} />
        {f.type === "blackhole" && <BlackholeFields f={f} set={set} />}
        {f.type === "kafka" && <KafkaDestFields f={f} set={set} />}
        {f.type !== "blackhole" && f.type !== "kafka" && (
          <OTLPFields
            f={f}
            set={set}
            lb={lb}
            setLb={setLb}
            headers={headers}
            setHeaders={setHeaders}
          />
        )}
        <SendFields f={f} set={set} />
        {spec && (
          <div class="hint">Saving restarts the destination; queued requests are dropped.</div>
        )}
        <ErrorBanner text={error} />
        <div class="inline">
          <button class="primary" onClick={() => void save()}>
            {spec ? "Save" : "Add"}
          </button>
          {spec && (
            <button
              onClick={() => {
                conn.test(spec.name);
              }}
            >
              Test connection
            </button>
          )}
          <button onClick={onClose}>Cancel</button>
        </div>
        <ErrorBanner text={conn.error} />
        {conn.report && <ConnTestResult report={conn.report} />}
      </div>
    </div>
  );
}

type Set = (p: Partial<DestConfig>) => void;

function NameType({ f, set, editing }: { f: DestConfig; set: Set; editing: boolean }): JSX.Element {
  return (
    <div class="form-grid">
      <label class="field">
        Name
        <input
          value={f.name}
          disabled={editing}
          placeholder="e.g. prod-collector"
          onInput={(e) => {
            set({ name: inputValue(e) });
          }}
        />
      </label>
      <label class="field">
        Type
        <Select
          value={f.type ?? ""}
          disabled
          options={[
            { value: "", label: "OTLP backend" },
            { value: "blackhole", label: "black hole (send nothing, always answer OK)" },
            { value: "kafka", label: "Kafka (produce to topics)" },
            { value: "arrow", label: "OTel Arrow (gRPC stream)" },
          ]}
          onChange={() => undefined}
        />
      </label>
    </div>
  );
}

function BlackholeFields({ f, set }: { f: DestConfig; set: Set }): JSX.Element {
  return (
    <>
      <div class="hint">
        Accepts everything, sends nothing.
        <Help doc="forwarding.md">
          As primary, exporters always get OK. The data is still counted and captured.
        </Help>
      </div>
      <div class="inline">
        <PrimaryCheck f={f} set={set} />
      </div>
      <div class="form-grid short">
        <label class="field">
          Timeout
          <input
            value={f.timeout}
            onInput={(e) => {
              set({ timeout: inputValue(e) });
            }}
          />
        </label>
        <QueueRetry f={f} set={set} />
      </div>
    </>
  );
}

function KafkaDestFields({ f, set }: { f: DestConfig; set: Set }): JSX.Element {
  return (
    <>
      <div class="hint">
        Sends each export request as one Kafka message.
        <KafkaHelp />
      </div>
      <KafkaFields
        k={f.kafka ?? blankKafka()}
        set={(kafka) => {
          set({ kafka });
        }}
      />
      <div class="inline">
        <PrimaryCheck f={f} set={set} />
      </div>
    </>
  );
}

// SendFields are the batching and the fault injection, for every type.
// They are rarely used, so they are in a closed Advanced section, open when
// one of them is set.
function SendFields({ f, set }: { f: DestConfig; set: Set }): JSX.Element {
  return (
    <details class="advanced" open={Boolean(f.batch ?? f.faults)}>
      <summary>Advanced: batching and fault injection</summary>
      <BatchFields
        batch={f.batch}
        onChange={(batch) => {
          set({ batch });
        }}
      />
      <FaultFields
        faults={f.faults}
        onChange={(faults) => {
          set({ faults });
        }}
      />
    </details>
  );
}

// useInView scrolls the form into view when it opens, so a click on Add or
// Edit shows it.
function useInView(): { current: HTMLDivElement | null } {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (el && "scrollIntoView" in el) {
      el.scrollIntoView({ block: "nearest", behavior: "smooth" });
    }
  }, []);
  return ref;
}
