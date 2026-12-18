// The fields of an OTLP backend destination.
import type { JSX } from "preact";

import { Lock } from "../components/popover";
import { Check, SignalChecks } from "../components/ui";
import { inputValue } from "../lib/hooks";
import type { DestConfig } from "../lib/types";
import { SIGNALS } from "../lib/types";
import { FROM_FILE } from "./kafkaFields";
import { Select } from "../components/select";

type Set = (p: Partial<DestConfig>) => void;

export interface LBForm {
  on: boolean;
  routing: string;
  dns: string;
  dnsInterval: string;
  endpointsText: string;
}

export function PrimaryCheck({ f, set }: { f: DestConfig; set: Set }): JSX.Element {
  return (
    <>
      <SignalChecks
        all={SIGNALS}
        value={f.signals}
        onChange={(signals) => {
          set({ signals });
        }}
      />
      <Check
        checked={f.primary}
        onChange={(primary) => {
          set({ primary });
        }}
      >
        primary (clients get its answer)
      </Check>
    </>
  );
}

interface Props {
  f: DestConfig;
  set: Set;
  lb: LBForm;
  setLb: (lb: LBForm) => void;
  headers: string;
  setHeaders: (h: string) => void;
}

function retryValue(enabled: boolean | null): string {
  if (enabled === null) {
    return "default";
  }
  return enabled ? "on" : "off";
}

function retryEnabled(v: string): boolean | null {
  return v === "default" ? null : v === "on";
}

export function QueueRetry({ f, set }: { f: DestConfig; set: Set }): JSX.Element {
  return (
    <>
      <label class="field">
        Queue size
        <input
          type="number"
          value={f.queue.size}
          onInput={(e) => {
            set({ queue: { ...f.queue, size: Number(inputValue(e)) } });
          }}
        />
      </label>
      <label class="field">
        Workers
        <input
          type="number"
          value={f.queue.workers}
          onInput={(e) => {
            set({ queue: { ...f.queue, workers: Number(inputValue(e)) } });
          }}
        />
      </label>
      <label class="field">
        Proxy retries
        <Select
          title="By default, the proxy retries for all destinations except the primary"
          value={retryValue(f.retry.enabled)}
          options={[
            { value: "default", label: "default (off if primary)" },
            { value: "on", label: "on" },
            { value: "off", label: "off" },
          ]}
          onChange={(v) => {
            set({ retry: { ...f.retry, enabled: retryEnabled(v) } });
          }}
        />
      </label>
      {f.retry.enabled !== false && <RetryTimes f={f} set={set} />}
    </>
  );
}

const RETRY_TIMES = [
  ["initial", "First retry after", "5s"],
  ["max", "Longest wait between retries", "30s"],
  ["max_elapsed", "Give up after", "5m"],
] as const;

// RetryTimes are the back-off times of the proxy's retries.
function RetryTimes({ f, set }: { f: DestConfig; set: Set }): JSX.Element {
  return (
    <>
      {RETRY_TIMES.map(([key, label, ph]) => (
        <label class="field" key={key}>
          {label}
          <input
            placeholder={ph}
            value={f.retry[key] ?? ""}
            onInput={(e) => {
              set({ retry: { ...f.retry, [key]: inputValue(e) } });
            }}
          />
        </label>
      ))}
    </>
  );
}

function Transport({ f, set, lbOn }: { f: DestConfig; set: Set; lbOn: boolean }): JSX.Element {
  return (
    <div class="form-grid">
      <label class="field">
        <span>
          Protocol
          <Lock />
        </span>
        <Select
          value={f.protocol}
          disabled
          title={FROM_FILE}
          options={[
            "grpc",
            "http/protobuf",
            "http/json",
            ...(f.type === "arrow" ? ["arrow"] : []),
          ].map((p) => ({ value: p, label: p }))}
          onChange={(v) => {
            set({ protocol: v });
          }}
        />
      </label>
      {!lbOn && (
        <label class="field" style={{ gridColumn: "span 2" }}>
          <span>
            Endpoint
            <Lock />
          </span>
          <input
            class="mono"
            value={f.endpoint}
            disabled
            title={FROM_FILE}
            placeholder={f.protocol === "grpc" ? "collector:4317" : "http://collector:4318"}
            onInput={(e) => {
              set({ endpoint: inputValue(e) });
            }}
          />
        </label>
      )}
      <label class="field">
        Compression
        <Select
          value={f.compression || "none"}
          options={["none", "gzip", "zstd", "snappy"].map((c) => ({ value: c, label: c }))}
          onChange={(v) => {
            set({ compression: v });
          }}
        />
      </label>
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
  );
}

function Balance({ lb, setLb }: { lb: LBForm; setLb: (lb: LBForm) => void }): JSX.Element {
  return (
    <div>
      <Check
        disabled
        checked={lb.on}
        onChange={(on) => {
          setLb({ ...lb, on });
        }}
      >
        load balance over several backends
      </Check>
      {lb.on && (
        <div class="form-grid" style={{ marginTop: "8px" }}>
          <label class="field">
            Routing
            <Select
              value={lb.routing}
              options={[
                { value: "trace_id", label: "by trace id (keeps traces together)" },
                { value: "service", label: "by service.name" },
                { value: "round_robin", label: "round robin (whole requests)" },
              ]}
              onChange={(v) => {
                setLb({ ...lb, routing: v });
              }}
            />
          </label>
          <label class="field">
            DNS name
            <input
              class="mono"
              value={lb.dns}
              disabled
              placeholder="collectors-headless:4317"
              onInput={(e) => {
                setLb({ ...lb, dns: inputValue(e) });
              }}
            />
          </label>
          {lb.dns && (
            <label class="field">
              Resolve the DNS name again every
              <input
                placeholder="30s"
                value={lb.dnsInterval}
                onInput={(e) => {
                  setLb({ ...lb, dnsInterval: inputValue(e) });
                }}
              />
            </label>
          )}
          <label class="field" style={{ gridColumn: "span 2" }}>
            …or static endpoints (one per line)
            <textarea
              rows={3}
              value={lb.endpointsText}
              disabled
              placeholder="collector-1:4317"
              onInput={(e) => {
                setLb({ ...lb, endpointsText: inputValue(e) });
              }}
            />
          </label>
        </div>
      )}
    </div>
  );
}

export function OTLPFields({ f, set, lb, setLb, headers, setHeaders }: Props): JSX.Element {
  const fwd = Array.isArray(f.forward_headers) ? f.forward_headers.join(", ") : f.forward_headers;
  return (
    <div class="stack">
      <Transport f={f} set={set} lbOn={lb.on} />
      <div class="inline">
        <PrimaryCheck f={f} set={set} />
        <Check
          disabled
          checked={!!f.tls.insecure}
          onChange={(insecure) => {
            set({ tls: { ...f.tls, insecure } });
          }}
        >
          plaintext (no TLS)
        </Check>
        <Check
          disabled
          checked={!!f.tls.insecure_skip_verify}
          onChange={(v) => {
            set({ tls: { ...f.tls, insecure_skip_verify: v } });
          }}
        >
          skip TLS verify
        </Check>
      </div>
      {f.type !== "arrow" && <Balance lb={lb} setLb={setLb} />}
      <div class="form-grid">
        <label class="field" style={{ gridColumn: "span 2" }}>
          <span>
            Headers (one &quot;key: value&quot; per line)
            <Lock />
          </span>
          <textarea
            rows={3}
            value={headers}
            disabled
            title={FROM_FILE}
            placeholder="x-api-key: ..."
            onInput={(e) => {
              setHeaders(inputValue(e));
            }}
          />
        </label>
        <label class="field" style={{ gridColumn: "span 2" }}>
          Forward inbound headers (comma separated)
          <input
            class="mono"
            value={fwd}
            placeholder="authorization"
            onInput={(e) => {
              set({ forward_headers: inputValue(e) });
            }}
          />
        </label>
      </div>
    </div>
  );
}
