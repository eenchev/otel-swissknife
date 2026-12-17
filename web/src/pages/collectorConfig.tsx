// Collector config: the proxy's live settings as an OpenTelemetry
// Collector config, with notes on what has no Collector equivalent.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { LintEditor } from "../components/lintEditor";
import { ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import type { CollectorConfig } from "../lib/colgenTypes";
import { KEY, counts } from "./collectorLint";

export const FILE_NAME = "otelcol-config.yaml";

export function downloadHref(text: string): string {
  return "data:application/yaml;charset=utf-8," + encodeURIComponent(text);
}

// openInLint puts the text in the Lint tab's editor and opens the tab.
export function openInLint(text: string): void {
  localStorage.setItem(KEY, text);
  location.hash = "#/lint";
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
      <button
        onClick={() => {
          openInLint(text);
        }}
      >
        Open in Lint
      </button>
    </div>
  );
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
  if (!cfg) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  // The findings are for the generated text; edits make them stale.
  const edited = text !== cfg.yaml;
  return (
    <div class="card stack">
      <div class="spread">
        <div>
          <h3>Collector config</h3>
          <div class="hint">
            The live settings of the proxy as an OpenTelemetry Collector (contrib) config. Header
            values and passwords are ${"{env:...}"} placeholders: set the environment variables.
          </div>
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
      <div class="hint">
        {edited ? "Edited: open in Lint to check it again." : counts(cfg.diagnostics)}
      </div>
      <LintEditor
        lang="yaml"
        label="Collector config"
        value={text}
        onInput={setText}
        marks={edited ? [] : cfg.diagnostics}
      />
    </div>
  );
}
