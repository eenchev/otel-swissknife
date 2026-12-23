// The transform and filter chain: edit it, test it on captured items,
// and put it in place.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help, More } from "../components/popover";
import { Check, ErrorBanner, Loading, Pill } from "../components/ui";
import { LintEditor } from "../components/lintEditor";
import { Managed } from "../components/managed";
import { ofIngestor } from "../lib/features";
import { api, message } from "../lib/api";
import { fmtNum } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
import { useOTTLLint } from "../lib/ottlLint";
import type { Processor, ProcessorList, StepStatus, StepType } from "../lib/processors";
import { EXAMPLES, clean, move, newStep, toConfig } from "../lib/processors";
import { SIGNALS, SIGNAL_TITLES, type Signal } from "../lib/types";
import { openSimulation } from "../lib/simDraft";
import { useMainPublish } from "./clusterPublish";
import { Select } from "../components/select";

interface StepProps {
  p: Processor;
  status?: StepStatus;
  contexts: ProcessorList["contexts"]; // of all signals
  lockSignal?: boolean; // shows the signal, but it cannot change
  onChange: (p: Processor) => void;
  onMove: (d: number) => void;
  onDelete: () => void;
}

// StepFields choose the signal and the context of a step, in its head.
function StepFields(props: StepProps & { contextNames: string[] }): JSX.Element {
  const { p, contextNames, onChange } = props;
  return (
    <span class="inline step-fields">
      <Select
        aria-label="Signal"
        title="Signal"
        value={p.signal}
        disabled={props.lockSignal}
        options={SIGNALS.filter((s) => s === p.signal || props.contexts[s]?.length).map((s) => ({
          value: s,
          label: SIGNAL_TITLES[s],
        }))}
        onChange={(v) => {
          onChange({ ...p, signal: v as Signal, context: undefined });
        }}
      />
      <Select
        aria-label="Context"
        title="OTTL context: what a line works on"
        value={p.context ?? contextNames[0] ?? ""}
        options={contextNames.map((c) => ({ value: c, label: c }))}
        onChange={(v) => {
          onChange({ ...p, context: v });
        }}
      />
    </span>
  );
}

function StepHead(props: StepProps & { contextNames: string[] }): JSX.Element {
  const { p, status: st, onChange, onMove, onDelete } = props;
  return (
    <div class="step-head">
      <h2>
        <Pill state={p.type === "filter" ? "warn" : "ok"}>{p.type}</Pill>
        <input
          aria-label="Step name"
          value={p.name}
          onInput={(e) => {
            onChange({ ...p, name: inputValue(e) });
          }}
        />
      </h2>
      <StepFields {...props} />
      {st && (
        <span class="hint step-counts">
          {fmtNum(st.items)} items · {fmtNum(st.dropped)} dropped · {fmtNum(st.errors)} errors
        </span>
      )}
      <Check
        checked={p.enabled !== false}
        onChange={(on) => {
          onChange({ ...p, enabled: on });
        }}
      >
        enabled
      </Check>
      <More
        actions={[
          {
            label: "Move up",
            onClick: () => {
              onMove(-1);
            },
          },
          {
            label: "Move down",
            onClick: () => {
              onMove(1);
            },
          },
          { label: "Remove", danger: true, onClick: onDelete },
        ]}
      />
    </div>
  );
}

// Examples adds an example line to a step.
function Examples(props: { type: StepType; add: (line: string) => void }): JSX.Element {
  return (
    <Select
      aria-label="Add an example"
      value=""
      options={[
        { value: "", label: "add an example line…" },
        ...EXAMPLES[props.type].map((x) => ({ value: x.label, label: x.label })),
      ]}
      onChange={(v) => {
        const ex = EXAMPLES[props.type].find((x) => x.label === v);
        if (ex) {
          props.add(ex.line);
        }
      }}
    />
  );
}

export function StepCard(props: StepProps): JSX.Element {
  const { p, status: st, onChange } = props;
  const contexts = props.contexts[p.signal] ?? [];
  const filter = p.type === "filter";
  const text = (filter ? p.conditions : p.statements) ?? [];
  const [marks, lintErr] = useOTTLLint(p.type, p.signal, p.context ?? contexts[0] ?? "", text);
  return (
    <div class="card">
      <StepHead {...props} contextNames={contexts} />
      <label class="field">
        {filter ? "Conditions: drop the item when any line is true" : "Statements, run in order"}
        <LintEditor
          lang="ottl"
          rows={Math.max(2, text.length)}
          value={text.join("\n")}
          marks={marks}
          placeholder={EXAMPLES[p.type][0]?.line ?? ""}
          onInput={(v) => {
            const l = v.split("\n");
            onChange(filter ? { ...p, conditions: l } : { ...p, statements: l });
          }}
          actions={
            <Examples
              type={p.type}
              add={(line) => {
                const l = [...text.filter((x) => x.trim() !== ""), line];
                onChange(filter ? { ...p, conditions: l } : { ...p, statements: l });
              }}
            />
          }
        />
      </label>
      {lintErr && <div class="hint">The OTTL check did not run: {lintErr}</div>}
      {st?.last_error && <div class="hint">Last error: {st.last_error}</div>}
    </div>
  );
}

function Toolbar(props: {
  dirty: boolean;
  add: (t: StepType) => void;
  apply: () => void;
  simulate: () => void;
  reset: () => void;
}): JSX.Element {
  return (
    <div class="spread">
      <span class="inline">
        <Help doc="transforms-and-filters.md">
          Steps run in order on every request the proxy forwards, with OpenTelemetry Transformation
          Language (OTTL). Stats and captures show the data as received.
        </Help>
        <button
          onClick={() => {
            props.add("filter");
          }}
        >
          + Filter
        </button>
        <button
          onClick={() => {
            props.add("transform");
          }}
        >
          + Transform
        </button>
      </span>
      <span class="inline">
        {props.dirty && <span class="hint">Not applied yet</span>}
        <button onClick={props.simulate}>Simulate this change</button>
        {props.dirty && (
          <button class="ghost" onClick={props.reset}>
            Discard changes
          </button>
        )}
        <button class="primary" disabled={!props.dirty} onClick={props.apply}>
          Apply
        </button>
      </span>
    </div>
  );
}

function NoSteps(): JSX.Element {
  return (
    <div class="empty">
      No steps: the proxy forwards everything unchanged. Add a filter to drop data (for example
      health checks) or a transform to change it (for example to remove an attribute). Then test the
      draft on captured items with Simulate this change before you apply it.
    </div>
  );
}

export function Processors({ live }: { live: boolean }): JSX.Element {
  const [list, err, reload] = usePoll(
    () => api<ProcessorList>(ofIngestor("/processors")),
    [],
    3000,
    live,
  );
  const [draft, setDraft] = useState<Processor[] | null>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const pub = useMainPublish("processors");
  const server = list?.processors.map(toConfig) ?? [];
  const dirty = draft !== null && JSON.stringify(clean(draft)) !== JSON.stringify(clean(server));
  useEffect(() => {
    if (list && draft === null) {
      setDraft(list.processors.map(toConfig));
    }
  }, [list, draft]);
  if (!list || !draft) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const apply = async (): Promise<void> => {
    try {
      if (pub.main) {
        setMsg(await pub.publish(clean(draft)));
        return;
      }
      const res = await api<ProcessorList>("/processors", {
        method: "PUT",
        body: { processors: clean(draft) },
      });
      setDraft(res.processors.map(toConfig));
      setMsg(null);
      reload();
    } catch (e) {
      setMsg(message(e));
    }
  };
  const set = (i: number, p: Processor): void => {
    setDraft(draft.map((x, j) => (j === i ? p : x)));
  };
  return (
    <Managed section="processors" class="stack tight">
      <Toolbar
        dirty={dirty}
        add={(t) => {
          setDraft([...draft, newStep(draft, t, "traces")]);
        }}
        apply={() => void apply()}
        simulate={() => {
          openSimulation({ processors: clean(draft) });
        }}
        reset={() => {
          setDraft(server);
          setMsg(null);
        }}
      />
      <ErrorBanner text={msg} />
      {pub.view}
      {draft.length === 0 && <NoSteps />}
      {draft.map((p, i) => (
        <StepCard
          key={i}
          p={p}
          status={list.processors.find((s) => s.name === p.name)}
          contexts={list.contexts}
          onChange={(np) => {
            set(i, np);
          }}
          onMove={(d) => {
            setDraft(move(draft, i, d));
          }}
          onDelete={() => {
            setDraft(draft.filter((_, j) => j !== i));
          }}
        />
      ))}
    </Managed>
  );
}
