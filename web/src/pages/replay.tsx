// Replay: send the items of a capture again, at a chosen speed or rate,
// with new timestamps and ids, and in a loop.
import type { ComponentChildren, JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Check, ErrorBanner, Pill } from "../components/ui";
import { api, message } from "../lib/api";
import { fmtNum } from "../lib/format";
import { inputValue, usePoll } from "../lib/hooks";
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

function num(e: Event): number {
  const n = Number(inputValue(e));
  return Number.isFinite(n) && n >= 0 ? n : 0;
}

function SpecFields(props: {
  s: ReplaySpec;
  set: (p: Partial<ReplaySpec>) => void;
  dests: DestStatus[];
  stored: boolean;
}): JSX.Element {
  const { s, set } = props;
  return (
    <div class="form-grid">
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
            set({ source: v as ReplaySpec["source"] });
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
      <label class="field">
        Speed (x real time, 0 = max)
        <input
          type="number"
          min="0"
          step="any"
          value={s.speed}
          onInput={(e) => {
            set({ speed: num(e) });
          }}
        />
      </label>
      <label class="field">
        Rate limit (requests/s, 0 = none)
        <input
          type="number"
          min="0"
          step="any"
          value={s.rate ?? 0}
          onInput={(e) => {
            set({ rate: num(e) });
          }}
        />
      </label>
      <label class="field">
        Passes (0 = loop until stopped)
        <input
          type="number"
          min="0"
          step="1"
          value={s.loops}
          onInput={(e) => {
            set({ loops: Math.floor(num(e)) });
          }}
        />
      </label>
      <div class="stack">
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
    </>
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
      </td>
      <td>{r.state === "running" && <button onClick={onStop}>Stop</button>}</td>
    </tr>
  );
}

// ReplayPanel starts replays of one capture. children (a capture picker)
// go above the replay fields.
export function ReplayPanel({
  capture,
  children,
}: {
  capture: CaptureInfo;
  children?: ComponentChildren;
}): JSX.Element {
  const [s, setS] = useState(() => blankReplay(capture));
  const [err, setErr] = useState<string | null>(null);
  const [dests] = usePoll(() => api<{ destinations: DestStatus[] }>("/destinations"), [], 10000);
  const [runs, , reload] = usePoll(() => api<{ replays: ReplayStatus[] }>("/replays"), [], 1000);
  const set = (p: Partial<ReplaySpec>): void => {
    setS({ ...s, ...p });
  };
  const start = async (): Promise<void> => {
    try {
      setErr(null);
      await api("/replays", { method: "POST", body: s });
      reload();
    } catch (e) {
      setErr(message(e));
    }
  };
  const stop = (id: string): void => {
    void api(`/replays/${id}/stop`, { method: "POST" }).then(reload);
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
      {children && <div class="form-grid">{children}</div>}
      <SpecFields s={s} set={set} dests={dests?.destinations ?? []} stored={!!capture.persist} />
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
                key={r.id}
                r={r}
                onStop={() => {
                  stop(r.id);
                }}
              />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
