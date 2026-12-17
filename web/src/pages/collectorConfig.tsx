// Collector config: the proxy's live settings as an OpenTelemetry
// Collector config, with notes on what has no Collector equivalent. The
// editor also lints any Collector config: change or paste the text, and the
// findings follow as you type.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { LintEditor, type Mark } from "../components/lintEditor";
import { ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import type { CollectorConfig } from "../lib/colgenTypes";
import { useDebounced } from "../lib/hooks";
import { counts } from "./collectorLint";

export const FILE_NAME = "otelcol-config.yaml";

export function downloadHref(text: string): string {
  return "data:application/yaml;charset=utf-8," + encodeURIComponent(text);
}

// Actions are the buttons above the editor.
function Actions(props: { text: string; onRegenerate: () => void }): JSX.Element {
  const { text } = props;
  const [copied, setCopied] = useState(false);
  return (
    <div class="inline">
      <button onClick={props.onRegenerate}>Regenerate</button>
      <button
        onClick={() => {
          void navigator.clipboard.writeText(text).then(() => {
            setCopied(true);
          });
        }}
      >
        {copied ? "Copied" : "Copy"}
      </button>
      <a class="btn" href={downloadHref(text)} download={FILE_NAME}>
        Download
      </a>
    </div>
  );
}

// useLint gives the findings of the text: those of the generated config,
// or, after a change, those of the lint API for the changed text.
function useLint(cfg: CollectorConfig | null, text: string): Mark[] {
  const src = useDebounced(text, 300);
  const [linted, setLinted] = useState<{ src: string; marks: Mark[] } | null>(null);
  const edited = cfg !== null && src !== cfg.yaml;
  useEffect(() => {
    if (!edited) {
      return;
    }
    let stale = false;
    api<{ diagnostics: Mark[] }>("/lint/collector", { method: "POST", body: { config: src } }).then(
      (r) => {
        if (!stale) {
          setLinted({ src, marks: r.diagnostics });
        }
      },
      () => undefined,
    );
    return () => {
      stale = true;
    };
  }, [src, edited]);
  if (!cfg || text === cfg.yaml) {
    return cfg?.diagnostics ?? [];
  }
  return linted?.src === text ? linted.marks : [];
}

export function CollectorConfigPage(): JSX.Element {
  const [cfg, setCfg] = useState<CollectorConfig | null>(null);
  const [text, setText] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [gen, setGen] = useState(0);
  useEffect(() => {
    let stale = false;
    api<CollectorConfig>("/collector-config")
      .then((c) => {
        if (!stale) {
          setCfg(c);
          setText(c.yaml);
          setErr(null);
        }
      })
      .catch((e: unknown) => {
        setErr(message(e));
      });
    return () => {
      stale = true;
    };
  }, [gen]);
  const marks = useLint(cfg, text);
  if (!cfg) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  return (
    <div class="card stack">
      <div class="spread">
        <div>
          <h3>
            Collector config
            <Help doc="collector-config-generator.md">
              The live settings of the proxy as an OpenTelemetry Collector (contrib) config. Header
              values and passwords are ${"{env:...}"} placeholders: set the environment variables.
              Change the text, or paste your own config, to lint it as you type. Red: the Collector
              refuses it, or it is wrong. Yellow: deprecated syntax or a likely mistake.
            </Help>
          </h3>
        </div>
        <Actions
          text={text}
          onRegenerate={() => {
            setGen(gen + 1);
          }}
        />
      </div>
      <ErrorBanner text={err} />
      {cfg.notes.length > 0 && (
        <ul class="hint">
          {cfg.notes.map((n, i) => (
            <li key={i}>{n}</li>
          ))}
        </ul>
      )}
      <div class="hint">{counts(marks)}</div>
      <LintEditor
        lang="yaml"
        label="Collector config"
        value={text}
        onInput={setText}
        marks={marks}
      />
    </div>
  );
}
