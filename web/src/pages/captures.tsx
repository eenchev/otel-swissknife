// Capture sessions of one signal: pick one, manage it, browse its items.
import type { JSX } from "preact";
import { askConfirm } from "../components/dialog";
import { useEffect, useState } from "preact/hooks";

import { Help, More } from "../components/popover";
import { CapturePicker } from "../components/capturePicker";
import { ErrorBanner } from "../components/ui";
import { api } from "../lib/api";
import { openInComposer } from "../lib/compose";
import { onMain } from "../lib/features";
import { describeFilter, describeSampling } from "../lib/filters";
import { fmtTime } from "../lib/format";
import { replaceQuery, useAttempt, usePoll } from "../lib/hooks";
import type { CaptureInfo, Signal } from "../lib/types";
import { importedText, useBundlePicker } from "./bundle";
import { CaptureForm } from "./captureForm";

const ITEM_NOUN: Record<Signal, string> = {
  traces: "spans",
  metrics: "data points",
  logs: "log records",
  profiles: "profiles",
};
import { ColumnPicker } from "./columnPicker";
import { ItemBrowser } from "./items";
import { sendHref } from "../lib/sendMode";

// tailText says what the live tail has. On Main, it is a sample that is some
// seconds old.
// In standalone mode, the picker already says it: the live tail and its size.
function tailText(c: CaptureInfo, signal: Signal): string {
  if (!onMain()) {
    return "";
  }
  const newest = c.newest ? `, newest from ${fmtTime(c.newest)}` : "";
  return `A sample of the last ${ITEM_NOUN[signal]}, no filter${newest}`;
}

function summary(c: CaptureInfo, signal: Signal): string {
  const base = c.tail ? tailText(c, signal) : describeFilter(c);
  const kept =
    c.matched && c.kept_ratio < 1 ? ` · kept ${(c.kept_ratio * 100).toFixed(1)}% of matches` : "";
  const text = base + describeSampling(c.sampling) + kept + (c.persist ? " · persisted" : "");
  return text.replace(/^ · /, "");
}

interface BarProps {
  list: CaptureInfo[];
  cur: CaptureInfo;
  signal: Signal;
  reload: () => void;
  onPick: (id: string) => void;
  onNew: () => void;
  onEdit: () => void;
  onDeleted: () => void;
  onImported: (id: string) => void;
}

// MainAction is the main button of the capture bar. A phone shows a short label.
function MainAction(p: { tail: boolean; onNew: () => void; onEdit: () => void }): JSX.Element {
  return p.tail ? (
    <button onClick={p.onNew} aria-label="New capture filter">
      <span>
        + New<span class="wide-only"> capture filter</span>
      </span>
    </button>
  ) : (
    <button onClick={p.onEdit} aria-label="Edit filter">
      <span>
        Edit<span class="wide-only"> filter</span>
      </span>
    </button>
  );
}

interface MoreArgs {
  p: BarProps;
  act: (action: string) => void;
  remove: () => void;
  bundle: () => void;
  columns: () => void;
}

// moreActions is the ⋯ menu of the capture bar.
function moreActions({ p, act, remove, bundle, columns }: MoreArgs) {
  const { cur, signal } = p;
  return [
    !cur.tail && { label: "New capture filter", onClick: p.onNew },
    {
      label: "Import bundle",
      title: "Show the items of a bundle file again",
      onClick: bundle,
    },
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
    {
      label: "Columns…",
      title: "Show or hide the columns of the list",
      onClick: columns,
    },
    { label: "Export JSONL", href: `/api/v1/captures/${cur.id}/export` },
    {
      label: "Export bundle",
      href: `/api/v1/captures/${cur.id}/bundle?download=1`,
      title: "One JSON file with the items, the filter and stats, with sensitive values masked",
    },
    {
      label: "Edit & resend all",
      title: "Newest 1000 items as one request",
      onClick: () => void openInComposer({ capture: cur.id, all: true }),
    },
    {
      label: "Replay",
      title: "Send the items again at their original timing",
      href: sendHref(signal, "replay", cur.id),
    },
    !cur.tail && { label: "Delete", danger: true, onClick: remove },
  ];
}

/**
 * CaptureBar is the top row of the item list: the capture picker, its
 * main action and the ⋯ menu with the rest.
 */
function CaptureBar(p: BarProps): JSX.Element {
  const { cur, signal } = p;
  const text = summary(cur, signal);
  const bundle = useBundlePicker(signal, p.onImported);
  const [cols, setCols] = useState(false);
  const [err, attempt] = useAttempt();
  const act = (action: string): void => {
    attempt(() => api(`/captures/${cur.id}/${action}`, { method: "POST" }).then(p.reload));
  };
  const remove = async (): Promise<void> => {
    if (
      await askConfirm({
        title: `Delete capture ${cur.name}?`,
        text: "Its items are removed.",
        ok: "Delete",
        danger: true,
      })
    ) {
      await api(`/captures/${cur.id}`, { method: "DELETE" });
      p.onDeleted();
    }
  };
  return (
    <div class="capture-bar">
      <div class="capture-row">
        <CapturePicker captures={p.list} value={cur.id} onChange={p.onPick} />
        <Help doc="capture.md">
          Each capture filter keeps the items that match its rules. Live tail keeps the newest items
          with no filter. Pick one to see its items below.
        </Help>
        <span class="capture-acts">
          <MainAction tail={cur.tail} onNew={p.onNew} onEdit={p.onEdit} />
          <More
            actions={moreActions({
              p,
              act,
              remove: () => {
                attempt(remove);
              },
              bundle: bundle.open,
              columns: () => {
                setCols(true);
              },
            })}
          />
        </span>
      </div>
      {text && <div class="hint">{text}</div>}
      <ErrorBanner text={err} />
      {cur.imported && <div class="hint">{importedText(cur.imported)}</div>}
      {cols && (
        <ColumnPicker
          signal={signal}
          onClose={() => {
            setCols(false);
          }}
        />
      )}
      {bundle.view}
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
      {editing && (
        <EditForm
          key={editing === "new" ? "" : editing.id} // another capture: a new form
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
        <ItemBrowser
          key={cur.id + (props.trace ?? "")}
          capture={cur}
          signal={signal}
          trace={props.trace}
          live={live}
          source={
            <CaptureBar
              list={list}
              cur={cur}
              signal={signal}
              reload={reload}
              onPick={setSel}
              onNew={() => {
                setEditing("new");
              }}
              onEdit={() => {
                setEditing(cur);
              }}
              onDeleted={() => {
                setSel(tail);
                reload();
              }}
              onImported={(id) => {
                setSel(id);
                reload();
              }}
            />
          }
        />
      )}
    </div>
  );
}
