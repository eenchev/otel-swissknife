// Collector config: the proxy's live settings as an OpenTelemetry
// Collector config. Notes on what has no Collector equivalent are comments
// at the top of the YAML. The
// editor also lints any Collector config: change or paste the text, and the
// findings follow as you type.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { type Target, TargetPicker, useTarget } from "../components/collectorTarget";
import { Help } from "../components/popover";
import { LintEditor, type Mark } from "../components/lintEditor";
import { CopyButton, ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import type { CollectorConfig } from "../lib/colgenTypes";
import { useDebounced } from "../lib/hooks";
import { counts } from "./collectorLint";

// Actions are the target picker and the buttons above the editor.
function Actions(props: {
  text: string;
  onRegenerate: () => void;
  picker: JSX.Element | null;
}): JSX.Element {
  return (
    <div class="inline">
      {props.picker}
      {/* The buttons stay together when the row wraps on a phone. */}
      <span class="inline nowrap">
        <button onClick={props.onRegenerate}>Regenerate</button>
        <CopyButton text={props.text} />
      </span>
    </div>
  );
}

// useLint gives the findings of the text: those of the generated config,
// or, after a change or with a target release, those of the lint API.
function useLint(cfg: CollectorConfig | null, text: string, target: Target | null): Mark[] {
  const src = useDebounced(text, 300);
  const [linted, setLinted] = useState<{ key: string; marks: Mark[] } | null>(null);
  const ask = cfg !== null && (src !== cfg.yaml || target !== null);
  const of = (t: string): string => JSON.stringify([t, target]);
  const key = of(src);
  useEffect(() => {
    if (!ask) {
      return;
    }
    let stale = false;
    api<{ diagnostics: Mark[] }>("/lint/collector", {
      method: "POST",
      body: target ? { config: src, target } : { config: src },
    }).then(
      (r) => {
        if (!stale) {
          setLinted({ key, marks: r.diagnostics });
        }
      },
      () => undefined,
    );
    return () => {
      stale = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- key holds src and target
  }, [key, ask]);
  if (!cfg || (text === cfg.yaml && target === null)) {
    return cfg?.diagnostics ?? [];
  }
  return linted?.key === of(text) ? linted.marks : [];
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
  const [target, setTarget, dists] = useTarget();
  const marks = useLint(cfg, text, target);
  if (!cfg) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  return (
    <div class="card stack">
      <div class="spread">
        <div>
          <h2>
            Collector config
            <Help doc="collector-config-generator.md">
              The live settings of the proxy as an OpenTelemetry Collector (contrib) config. Header
              values and passwords are ${"{env:...}"} placeholders: set the environment variables.
              Change the text, or paste your own config, to lint it as you type. Red: the Collector
              refuses it, or it is wrong. Yellow: deprecated syntax or a likely mistake. Choose a
              distribution and a version to also check the components and options of that release.
            </Help>
          </h2>
        </div>
        <Actions
          picker={<TargetPicker target={target} onChange={setTarget} dists={dists} />}
          text={text}
          onRegenerate={() => {
            setGen(gen + 1);
          }}
        />
      </div>
      <ErrorBanner text={err} />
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
