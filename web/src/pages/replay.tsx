// Replay: send the items of a capture again, at a chosen speed or rate,
// with new timestamps and ids, and in a loop.
import type { ComponentChildren, JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Check, ErrorBanner, NumberField, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { ofIngestor, runPath } from "../lib/features";
import { fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { CaptureInfo, DestStatus, ReplaySpec, ReplayStatus } from "../lib/types";
import { Select } from "../components/select";

export function blankReplay(c: CaptureInfo): ReplaySpec {
  return { capture: c.id, source: "memory", speed: 1, loops: 1, time_shift: true };
}

// replayText says in words what a spec does.
export function replayText(s: ReplaySpec): string {
  const speed = s.speed > 0 ? `at ${String(s.speed)}x speed` : "as fast as possible";
  const rate = s.rate ? `, at most ${String(s.rate)} requests/s` : "";
  const loops =
    s.loops > 0 ? `${String(s.loops)} time${s.loops === 1 ? "" : "s"}` : "until stopped";
  const to = s.destination ? `to ${s.destination}` : "through the proxy pipeline";
  return `Send ${to} ${speed}${rate}, ${loops}.`;
}

function SpecFields(props: {
  s: ReplaySpec;
  set: (p: Partial<ReplaySpec>) => void;
  dests: DestStatus[];
  stored: boolean;
  children?: ComponentChildren;
}): JSX.Element {
  const { s, set } = props;
  return (
    <div class="form-grid">
      {props.children}
      <label class="field">
        Target
        <Select
          value={s.destination ?? ""}
          options={[
            { value: "", label: "the proxy pipeline (all destinations)" },
            ...props.dests.map((d) => ({ value: d.config.name, label: d.config.name })),
          ]}
          onChange={(v) => {
            set({ destination: v || undefined });
          }}
        />
      </label>
      <label class="field">
        Items from
        <Select
          value={s.source ?? "memory"}
          options={[
            { value: "memory", label: "memory (the buffer)" },
            { value: "store", label: "the store (all saved items)", disabled: !props.stored },
          ]}
          onChange={(v) => {
            set({ source: v });
          }}
        />
      </label>
      <Timing s={s} set={set} />
    </div>
  );
}

function Timing({ s, set }: { s: ReplaySpec; set: (p: Partial<ReplaySpec>) => void }): JSX.Element {
  return (
    <>
      <NumberField
        label="Speed"
        unit="× real time"
        none="as fast as possible"
        value={s.speed}
        onChange={(speed) => {
          set({ speed });
        }}
      />
      <NumberField
        label="Rate limit"
        unit="requests/s"
        none="no limit"
        value={s.rate ?? 0}
        onChange={(rate) => {
          set({ rate });
        }}
      />
      <NumberField
        label="Passes"
        step="1"
        min="1"
        disabled={s.loops === 0}
        value={s.loops === 0 ? 1 : s.loops}
        onChange={(n) => {
          set({ loops: Math.max(1, Math.floor(n)) });
        }}
      />
    </>
  );
}

function Options({
  s,
  set,
}: {
  s: ReplaySpec;
  set: (p: Partial<ReplaySpec>) => void;
}): JSX.Element {
  return (
    <div class="inline">
      <Check
        checked={s.loops === 0}
        onChange={(loop) => {
          set({ loops: loop ? 0 : 1 });
        }}
      >
        loop until stopped
      </Check>
      <Check
        checked={!!s.time_shift}
        onChange={(v) => {
          set({ time_shift: v });
        }}
      >
        move timestamps to now
      </Check>
      <Check
        checked={!!s.new_ids}
        onChange={(v) => {
          set({ new_ids: v });
        }}
      >
        new trace and span ids each pass
      </Check>
    </div>
  );
}

const pills: Record<ReplayStatus["state"], string> = {
  running: "ok",
  done: "idle",
  stopped: "disabled",
  failed: "error",
};

function RunRow({ r, onStop }: { r: ReplayStatus; onStop: () => void }): JSX.Element {
  return (
    <tr>
      <td>
        <Pill state={pills[r.state]}>{r.state}</Pill>
      </td>
      <td>{replayText(r.spec)}</td>
      <td>
        pass {r.pass} · {fmtNum(r.requests)} requests · {fmtNum(r.items)} items
        {r.errors > 0 && <span title={r.error}> · {fmtNum(r.errors)} errors</span>}
        {r.errors === 0 && r.error && <div class="hint">{r.error}</div>}
        {r.ingestor && <div class="hint">via ingestor {r.ingestor}</div>}
      </td>
      <td>{r.state === "running" && <button onClick={onStop}>Stop</button>}</td>
    </tr>
  );
}

// ReplayPanel starts replays of one capture. children (a capture picker)
// go before the replay fields.
export function ReplayPanel({
  capture,
  children,
}: {
  capture: CaptureInfo;
  children?: ComponentChildren;
}): JSX.Element {
  const [s, setS] = useState(() => blankReplay(capture));
  const [err, setErr] = useState<string | null>(null);
  const [dests] = usePoll(
    () => api<{ destinations: DestStatus[] }>(ofIngestor("/destinations")),
    [],
    10000,
  );
  const [runs, , reload] = usePoll(() => api<{ replays: ReplayStatus[] }>("/replays"), [], 1000);
  const set = (p: Partial<ReplaySpec>): void => {
    setS({ ...s, ...p });
  };
  const start = async (): Promise<void> => {
    try {
      setErr(null);
      await api(ofIngestor("/replays"), { method: "POST", body: s });
      reload();
    } catch (e) {
      setErr(message(e));
    }
  };
  const stop = (r: ReplayStatus): void => {
    void api(runPath("replays", r, "/stop"), { method: "POST" }).then(reload, (e: unknown) => {
      setErr(message(e));
    });
  };
  const mine = (runs?.replays ?? []).filter((r) => r.spec.capture === capture.id);
  return (
    <div class="card stack">
      <h2>
        Replay {capture.name}
        <Help doc="replay.md">
          Sends the captured items again in their original order and timing. Replayed requests are
          not captured again.
        </Help>
      </h2>
      <SpecFields s={s} set={set} dests={dests?.destinations ?? []} stored={!!capture.persist}>
        {children}
      </SpecFields>
      <Options s={s} set={set} />
      <ErrorBanner text={err} />
      <div class="inline">
        <button class="primary" onClick={() => void start()}>
          Start replay
        </button>
        <span class="hint">{replayText(s)}</span>
      </div>
      {mine.length > 0 && (
        <table>
          <tbody>
            {mine.map((r) => (
              <RunRow
                key={runPath("replays", r)}
                r={r}
                onStop={() => {
                  stop(r);
                }}
              />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
