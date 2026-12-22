// Collector config: two ways in. Generate shows the proxy's live settings
// as an OpenTelemetry Collector config, with the notes on what has no
// Collector equivalent as a list above the editor. Paste lints your own
// Collector config. In both, the findings follow as you type.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import {
  type Target,
  TargetPicker,
  useTarget,
  useValidator,
  type ValidatorInfo,
} from "../components/collectorTarget";
import { Help } from "../components/popover";
import { LintEditor, type Mark } from "../components/lintEditor";
import { CopyButton, ErrorBanner, Loading, Seg } from "../components/ui";
import { api, message } from "../lib/api";
import type { CollectorConfig } from "../lib/colgenTypes";
import { onMain } from "../lib/features";
import { useDebounced } from "../lib/hooks";
import { counts } from "./collectorLint";

type Source = "generate" | "paste";

const SOURCES = [
  ["generate", "Generate from this proxy"],
  ["paste", "Paste my config"],
] as const;

// Main has no pipeline of its own to generate from: it only lints.
const NO_CONFIG: CollectorConfig = { yaml: "", notes: [], diagnostics: [] };

/** stripNotes takes away the comment block on top of a generated config: the notes show as a list. */
export function stripNotes(yaml: string): string {
  const lines = yaml.split("\n");
  let i = 0;
  while (i < lines.length && (lines[i]?.startsWith("#") ?? false)) {
    i++;
  }
  return lines.slice(i).join("\n");
}

// Actions are the target picker and the buttons above the editor.
function Actions(props: {
  text: string;
  onRegenerate?: () => void;
  picker: JSX.Element | null;
}): JSX.Element {
  return (
    <div class="inline">
      {props.picker}
      {/* The buttons stay together when the row wraps on a phone. */}
      <span class="inline nowrap">
        {props.onRegenerate && <button onClick={props.onRegenerate}>Regenerate</button>}
        <CopyButton text={props.text} />
      </span>
    </div>
  );
}

// Notes are what the Collector does not do in the same way as the proxy.
function Notes({ notes }: { notes: string[] }): JSX.Element | null {
  if (!notes.length) {
    return null;
  }
  return (
    <details class="colgen-notes">
      <summary>
        {notes.length} {notes.length === 1 ? "note" : "notes"}: settings that the Collector does not
        do in the same way
      </summary>
      <ul>
        {notes.map((n) => (
          <li key={n}>{n}</li>
        ))}
      </ul>
    </details>
  );
}

const VALIDATE_KEY = "osk-otelcol-validate";

// ValidateBox turns the otelcol validate run on and off. It shows only
// when the proxy has a Collector binary (--otelcol-validate).
function ValidateBox(props: { on: boolean; set: (on: boolean) => void }): JSX.Element {
  return (
    <label class="check" title="Also run otelcol validate of the Collector binary of the proxy">
      <input
        type="checkbox"
        role="switch"
        class="switch"
        checked={props.on}
        onChange={(e) => {
          props.set((e.target as HTMLInputElement).checked);
        }}
      />
      Validate with otelcol
    </label>
  );
}

// ValidatorNote shows the Collector binary. Only the startup flag sets it.
function ValidatorNote(props: { info: ValidatorInfo }): JSX.Element {
  const { info } = props;
  return (
    <div class="hint wrap-anywhere">
      otelcol validate runs {info.command} {info.version}
      {info.path && (
        <>
          {" "}
          at <code>{info.path}</code>
        </>
      )}
      . Set at startup with <code class="nowrap">--otelcol-validate</code>.
    </div>
  );
}

// useValidate gives the binary, the validate choice and its setter; the
// browser keeps the choice.
function useValidate(): [ValidatorInfo | null, boolean, (on: boolean) => void] {
  const info = useValidator();
  const [on, setOn] = useState(() => localStorage.getItem(VALIDATE_KEY) === "1");
  const set = (v: boolean): void => {
    if (v) {
      localStorage.setItem(VALIDATE_KEY, "1");
    } else {
      localStorage.removeItem(VALIDATE_KEY);
    }
    setOn(v);
  };
  return [info, info !== null && on, set];
}

// useLint gives the findings of the text: those of the generated config,
// or, after a change, with a target release or with validate, those of the
// lint API.
function useLint(
  cfg: CollectorConfig | null,
  text: string,
  target: Target | null,
  validate: boolean,
): Mark[] {
  const src = useDebounced(text, 300);
  const [linted, setLinted] = useState<{ key: string; marks: Mark[] } | null>(null);
  const plain = target === null && !validate;
  const ask = cfg !== null && (src !== cfg.yaml || !plain);
  const of = (t: string): string => JSON.stringify([t, target, validate]);
  const key = of(src);
  useEffect(() => {
    if (!ask) {
      return;
    }
    let stale = false;
    api<{ diagnostics: Mark[] }>("/lint/collector", {
      method: "POST",
      body: { config: src, ...(target ? { target } : {}), ...(validate ? { validate } : {}) },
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
    // eslint-disable-next-line react-hooks/exhaustive-deps -- key holds src, target and validate
  }, [key, ask]);
  if (!cfg || (text === cfg.yaml && plain)) {
    return cfg?.diagnostics ?? [];
  }
  return linted?.key === of(text) ? linted.marks : [];
}

// useGenerated makes the config from the live settings, again for each gen.
function useGenerated(gen: number, main: boolean): [CollectorConfig | null, string | null] {
  const [cfg, setCfg] = useState<CollectorConfig | null>(null);
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    if (main) {
      return;
    }
    let stale = false;
    api<CollectorConfig>("/collector-config")
      .then((c) => {
        if (!stale) {
          setCfg(c);
          setErr(null);
        }
      })
      .catch((e: unknown) => {
        setErr(message(e));
      });
    return () => {
      stale = true;
    };
  }, [gen, main]);
  return main ? [NO_CONFIG, null] : [cfg, err];
}

// SourcePick chooses between the generated config and a pasted one.
function SourcePick(props: { value: Source; onChange: (v: Source) => void }): JSX.Element {
  if (onMain()) {
    return (
      <div class="hint">
        Main has no receivers and destinations to generate a config from: they are in the config of
        each ingestor.
      </div>
    );
  }
  return (
    <Seg options={SOURCES} value={props.value} onChange={props.onChange} label="Config source" />
  );
}

export function CollectorConfigPage(): JSX.Element {
  const main = onMain();
  const [text, setText] = useState("");
  const [gen, setGen] = useState(0);
  const [picked, setSource] = useState<Source>("generate");
  const source = main ? "paste" : picked;
  const [cfg, err] = useGenerated(gen, main);
  useEffect(() => {
    setText(stripNotes(cfg?.yaml ?? ""));
  }, [cfg]);
  const [target, setTarget, dists] = useTarget();
  const [validator, validate, setValidate] = useValidate();
  const marks = useLint(cfg, text, target, validate);
  if (!cfg) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const pick = (v: Source): void => {
    setSource(v);
    setText(v === "generate" ? stripNotes(cfg.yaml) : "");
  };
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
              When the proxy has a Collector binary, Validate with otelcol also runs otelcol
              validate on the config.
            </Help>
          </h2>
        </div>
        <Actions
          picker={<TargetPicker target={target} onChange={setTarget} dists={dists} />}
          text={text}
          onRegenerate={
            source === "generate"
              ? () => {
                  setGen(gen + 1);
                }
              : undefined
          }
        />
      </div>
      <SourcePick value={source} onChange={pick} />
      <ErrorBanner text={err} />
      {source === "generate" && <Notes notes={cfg.notes} />}
      <div class="hint">{text.trim() ? counts(marks) : "Paste a Collector config to lint it."}</div>
      {validator && <ValidatorNote info={validator} />}
      <LintEditor
        lang="yaml"
        label="Collector config"
        rows={24}
        placeholder={source === "paste" ? "receivers:\n  otlp:\n    protocols: …" : undefined}
        value={text}
        onInput={setText}
        marks={marks}
        actions={validator ? <ValidateBox on={validate} set={setValidate} /> : undefined}
      />
    </div>
  );
}
