// Capture sessions of one signal: pick one, manage it, browse its items.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { Help, More } from "../components/popover";
import { ErrorBanner, HeadAction, Pill } from "../components/ui";
import { api } from "../lib/api";
import { openInComposer } from "../lib/compose";
import { describeFilter, describeSampling } from "../lib/filters";
import { fmtNum } from "../lib/format";
import { replaceQuery, usePoll } from "../lib/hooks";
import type { CaptureInfo, Signal } from "../lib/types";
import { ImportBundle, importedText } from "./bundle";
import { CaptureForm } from "./captureForm";

const ITEM_NOUN: Record<Signal, string> = {
  traces: "spans",
  metrics: "data points",
  logs: "log records",
  profiles: "profiles",
};
import { ItemBrowser } from "./items";
import { ReplayPanel } from "./replay";

function Chip(props: { c: CaptureInfo; active: boolean; onPick: () => void }): JSX.Element {
  const { c } = props;
  return (
    <button
      type="button"
      class={props.active ? "capture-chip active" : "capture-chip"}
      aria-pressed={props.active}
      onClick={props.onPick}
    >
      <span class="name">
        {c.name}
        {c.paused && (
          <>
            {" "}
            <Pill state="disabled">paused</Pill>
          </>
        )}
      </span>
      <span class="rules">{c.tail ? "no filter: everything" : describeFilter(c)}</span>
      <span class="meta">
        {c.tail ? "" : fmtNum(c.matched) + " matched · "}
        {c.buffered}/{c.capacity} kept
      </span>
    </button>
  );
}

function summary(c: CaptureInfo, signal: Signal): string {
  const base = c.tail
    ? `The last ${String(c.capacity)} ${ITEM_NOUN[signal]}, no filter.`
    : describeFilter(c);
  const kept =
    c.matched && c.kept_ratio < 1 ? ` · kept ${(c.kept_ratio * 100).toFixed(1)}% of matches` : "";
  return base + describeSampling(c.sampling) + kept + (c.persist ? " · persisted" : "");
}

interface HeaderProps {
  cur: CaptureInfo;
  signal: Signal;
  reload: () => void;
  onEdit: () => void;
  onDeleted: () => void;
}

function CaptureHeader({ cur, signal, reload, onEdit, onDeleted }: HeaderProps): JSX.Element {
  const act = (action: string): void => {
    void api(`/captures/${cur.id}/${action}`, { method: "POST" }).then(reload);
  };
  const [replaying, setReplaying] = useState(false);
  const remove = async (): Promise<void> => {
    if (confirm("Delete capture " + cur.name + "?")) {
      await api(`/captures/${cur.id}`, { method: "DELETE" });
      onDeleted();
    }
  };
  return (
    <>
      <div class="card">
        <div class="spread">
          <div>
            {/* The chip above shows the name; the heading stays for screen readers. */}
            <h2 class="sr-only">{cur.name}</h2>
            <div class="hint">{summary(cur, signal)}</div>
            {cur.imported && <div class="hint">{importedText(cur.imported)}</div>}
          </div>
          <div class="inline">
            {!cur.tail && <button onClick={onEdit}>Edit filter</button>}
            <More
              actions={[
                {
                  label: cur.paused ? "Resume" : "Pause",
                  onClick: () => {
                    act(cur.paused ? "resume" : "pause");
                  },
                },
                {
                  label: "Clear",
                  onClick: () => {
                    act("clear");
                  },
                },
                { label: "Export JSONL", href: `/api/v1/captures/${cur.id}/export` },
                {
                  label: "Export bundle",
                  href: `/api/v1/captures/${cur.id}/bundle?download=1`,
                  title:
                    "One JSON file with the items, the filter and stats, with sensitive values masked",
                },
                {
                  label: "Edit & resend all",
                  title: "Newest 1000 items as one request",
                  onClick: () => void openInComposer({ capture: cur.id, all: true }),
                },
                {
                  label: "Replay",
                  title: "Send the items again at their original timing",
                  onClick: () => {
                    setReplaying(true);
                  },
                },
                !cur.tail && { label: "Delete", danger: true, onClick: () => void remove() },
              ]}
            />
          </div>
        </div>
      </div>
      {replaying && (
        <ReplayPanel
          key={cur.id}
          capture={cur}
          onClose={() => {
            setReplaying(false);
          }}
        />
      )}
    </>
  );
}

function CaptureList(props: {
  signal: Signal;
  list: CaptureInfo[];
  cur: CaptureInfo | undefined;
  onPick: (id: string) => void;
  onImported: (id: string) => void;
  onNew: () => void;
}): JSX.Element {
  return (
    <div class="card">
      <div class="head">
        <h2>
          Capture filters ({props.list.length})
          <Help doc="capture.md">
            Each filter keeps the items that match its rules. Click a filter to see its items below.
          </Help>
        </h2>
        <div class="head-acts">
          <ImportBundle signal={props.signal} onImported={props.onImported} />
          <HeadAction icon="add" label="New capture filter" onClick={props.onNew} />
        </div>
      </div>
      <div class="capture-list">
        {props.list.map((c) => (
          <Chip
            key={c.id}
            c={c}
            active={props.cur?.id === c.id}
            onPick={() => {
              props.onPick(c.id);
            }}
          />
        ))}
      </div>
    </div>
  );
}

type Editing = null | "new" | CaptureInfo;

function EditForm(props: {
  signal: Signal;
  editing: "new" | CaptureInfo;
  onClose: () => void;
  onSaved: (id: string) => void;
}): JSX.Element {
  return (
    <CaptureForm
      signal={props.signal}
      spec={props.editing === "new" ? null : props.editing}
      onClose={props.onClose}
      onSaved={(info) => {
        props.onSaved(info.id);
      }}
    />
  );
}

// useCaptureInURL keeps the chosen capture in the URL, for a shared link.
function useCaptureInURL(cur: CaptureInfo | undefined, tail: string): void {
  const id = cur?.id;
  useEffect(() => {
    if (id) {
      replaceQuery({ capture: id === tail ? null : id });
    }
  }, [id, tail]);
}

export function Captures(props: {
  signal: Signal;
  initial: string | null;
  trace?: string;
  live: boolean;
}): JSX.Element {
  const { signal, initial, live } = props;
  const tail = "tail-" + signal;
  const [sel, setSel] = useState(initial ?? tail);
  const [editing, setEditing] = useState<Editing>(null);
  const [caps, err, reload] = usePoll(
    () => api<{ captures: CaptureInfo[] }>(`/captures?signal=${signal}`),
    [signal],
    2000,
    live,
  );
  useEffect(() => {
    setSel(initial ?? tail);
  }, [initial, tail]);
  const list = caps?.captures ?? [];
  const cur = list.find((c) => c.id === sel) ?? list[0];
  useCaptureInURL(cur, tail);
  return (
    <div class="stack">
      <ErrorBanner text={err} />
      <CaptureList
        signal={signal}
        list={list}
        cur={cur}
        onPick={setSel}
        onImported={(id) => {
          setSel(id);
          reload();
        }}
        onNew={() => {
          setEditing("new");
        }}
      />
      {editing && (
        <EditForm
          signal={signal}
          editing={editing}
          onClose={() => {
            setEditing(null);
          }}
          onSaved={(id) => {
            setEditing(null);
            setSel(id);
            reload();
          }}
        />
      )}
      {cur && (
        <CaptureHeader
          cur={cur}
          signal={signal}
          reload={reload}
          onEdit={() => {
            setEditing(cur);
          }}
          onDeleted={() => {
            setSel(tail);
            reload();
          }}
        />
      )}
      {cur && (
        <ItemBrowser
          key={cur.id + (props.trace ?? "")}
          capture={cur}
          signal={signal}
          trace={props.trace}
          live={live}
        />
      )}
    </div>
  );
}
