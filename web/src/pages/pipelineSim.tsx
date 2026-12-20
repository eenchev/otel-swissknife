// Pipeline simulation: runs captured items through the live pipeline and a
// draft pipeline, in memory, and shows the counts and reasons of each stage
// and what each destination would get. It sends nothing.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { LintEditor } from "../components/lintEditor";
import { Help } from "../components/popover";
import { Select } from "../components/select";
import { HeadAction, Pill, scrollRegion } from "../components/ui";
import { api, message } from "../lib/api";
import { fmtNum } from "../lib/format";
import {
  delta,
  deliveryText,
  destRows,
  STAGE_TITLES,
  type SimCount,
  type SimDestination,
  type SimReason,
  type SimResult,
} from "../lib/pipesim";
import type { CaptureInfo } from "../lib/types";

function CountCell({ c }: { c: SimCount }): JSX.Element {
  const traces = c.traces ? ` · ${fmtNum(c.traces)} traces` : "";
  return (
    <span class="sim-count">
      <span>{fmtNum(c.items)} items</span>
      <span class="hint">
        {fmtNum(c.requests)} req{traces}
      </span>
    </span>
  );
}

function Reasons({ list }: { list: SimReason[] }): JSX.Element {
  if (list.length === 0) {
    return <span class="hint">–</span>;
  }
  return (
    <ul class="sim-reasons">
      {list.map((r) => (
        <li key={r.reason}>
          <span class="num">{fmtNum(r.items)}</span> {r.reason}
        </li>
      ))}
    </ul>
  );
}

function Change({ draft, cur }: { draft: number; cur: number }): JSX.Element {
  const d = delta(draft, cur);
  return <span class={d === "±0" ? "hint" : "sim-delta"}>{d}</span>;
}

function StageTable({ res }: { res: SimResult }): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>Stages</h2>
      </div>
      <div {...scrollRegion("Stages")}>
        <table class="sim-table">
          <thead>
            <tr>
              <th>Stage</th>
              <th>Current: out</th>
              <th>Draft: out</th>
              <th class="num">Change</th>
              <th>Why (draft)</th>
            </tr>
          </thead>
          <tbody>
            {res.draft.stages.map((st, i) => {
              const cur = res.current.stages[i];
              return (
                <tr key={st.name}>
                  <td>{STAGE_TITLES[st.name]}</td>
                  <td class="small">{cur ? <CountCell c={cur.out} /> : "–"}</td>
                  <td class="small">
                    <CountCell c={st.out} />
                  </td>
                  <td class="num">
                    <Change draft={st.out.items} cur={cur?.out.items ?? 0} />
                  </td>
                  <td class="small">
                    <Reasons list={st.reasons} />
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function destState(d: SimDestination | undefined): JSX.Element {
  if (!d) {
    return <Pill state="disabled">not in draft</Pill>;
  }
  if (d.disabled) {
    return <Pill state="disabled">disabled</Pill>;
  }
  return (
    <span class="small">
      <CountCell c={d.sent} />
    </span>
  );
}

function Backends({ d }: { d: SimDestination | undefined }): JSX.Element | null {
  if (!d?.backends?.length) {
    return null;
  }
  return (
    <ul class="sim-reasons">
      {d.backends.map((b) => (
        <li key={b.endpoint}>
          <span class="num">{fmtNum(b.items)}</span> <span class="mono">{b.endpoint}</span>
        </li>
      ))}
    </ul>
  );
}

function DestTable({ res }: { res: SimResult }): JSX.Element {
  const rows = destRows(res);
  return (
    <div class="card flush">
      <div class="head">
        <h2>Destinations</h2>
      </div>
      {rows.length === 0 ? (
        <div class="empty">No destinations: the proxy sends nothing.</div>
      ) : (
        <div {...scrollRegion("Destinations")}>
          <table class="sim-table">
            <thead>
              <tr>
                <th>Destination</th>
                <th>Current: sent</th>
                <th>Draft: sent</th>
                <th class="num">Change</th>
                <th>Backends and reasons (draft)</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.name}>
                  <td>
                    <span class="mono">{r.name}</span>
                    {r.draft?.primary && <span class="hint"> · primary</span>}
                    {r.draft?.batching && <span class="hint"> · batching</span>}
                  </td>
                  <td>{destState(r.cur)}</td>
                  <td>{destState(r.draft)}</td>
                  <td class="num">
                    <Change draft={r.draft?.sent.items ?? 0} cur={r.cur?.sent.items ?? 0} />
                  </td>
                  <td class="small">
                    <Backends d={r.draft} />
                    <Reasons list={r.draft?.reasons ?? []} />
                    {r.draft?.delivery && <div class="hint">{deliveryText(r.draft.delivery)}</div>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function useCaptures(): CaptureInfo[] {
  const [captures, setCaptures] = useState<CaptureInfo[]>([]);
  useEffect(() => {
    api<{ captures: CaptureInfo[] }>("/captures").then(
      (r) => {
        setCaptures(r.captures.filter((c) => !c.tail));
      },
      () => {
        setCaptures([]);
      },
    );
  }, []);
  return captures;
}

function useLiveDraft(): [string, (v: string) => void, () => void] {
  const [draft, setDraft] = useState("");
  const load = (): void => {
    api<{ draft: string }>("/pipeline/simulate/draft").then(
      (r) => {
        setDraft(r.draft);
      },
      () => {
        setDraft("");
      },
    );
  };
  useEffect(load, []);
  return [draft, setDraft, load];
}

function Results({ res }: { res: SimResult }): JSX.Element {
  const notes = [...new Set([...res.draft.notes])];
  return (
    <>
      <div class="hint" role="status">
        Simulated {fmtNum(res.items)} captured items{res.capped ? " (the newest only)" : ""}. No
        data was sent.
      </div>
      {notes.map((n) => (
        <div class="banner" key={n}>
          {n}
        </div>
      ))}
      <StageTable res={res} />
      <DestTable res={res} />
    </>
  );
}

export function PipelineSim(): JSX.Element {
  const [draft, setDraft, reset] = useLiveDraft();
  const [capture, setCapture] = useState("");
  const [res, setRes] = useState<SimResult | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const captures = useCaptures();
  const run = async (): Promise<void> => {
    setBusy(true);
    try {
      setRes(
        await api<SimResult>("/pipeline/simulate", { method: "POST", body: { capture, draft } }),
      );
      setErr("");
    } catch (e) {
      setErr(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="stack">
      <div class="card">
        <div class="head">
          <h2>
            Pipeline simulation
            <Help doc="pipeline-simulation.md">
              Change the draft and run it on captured items. The simulation runs the transforms and
              filters, sampling, routing, load balancing, batching and backend limits in memory. It
              compares the draft with the live pipeline and sends no data.
            </Help>
          </h2>
          <div class="head-tools">
            <Pill state="ok">Dry run: sends nothing</Pill>
          </div>
          <HeadAction
            icon="reset"
            label="Reset"
            title="Load the live pipeline again"
            onClick={reset}
          />
        </div>
        <LintEditor
          lang="yaml"
          rows={14}
          label="Draft pipeline"
          value={draft}
          onInput={setDraft}
          actions={
            <>
              <Select
                aria-label="Capture"
                value={capture}
                options={[
                  { value: "", label: "Live tails" },
                  ...captures.map((c) => ({ value: c.id, label: c.name })),
                ]}
                onChange={setCapture}
              />
              <button class="primary" disabled={busy} onClick={() => void run()}>
                Run simulation
              </button>
            </>
          }
        />
        {err && (
          <div class="banner error" style={{ marginTop: "10px" }}>
            {err}
          </div>
        )}
      </div>
      {res && <Results res={res} />}
    </div>
  );
}
