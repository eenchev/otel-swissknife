// The items picked in the list, and the actions on all of them at once.
import type { JSX } from "preact";

import { openInComposer } from "../lib/compose";
import type { CaptureInfo, CapturedItem } from "../lib/types";

/** toJSONL is the picked items, one JSON object per line, in list order. */
export function toJSONL(items: CapturedItem[], picked: Set<number>): string {
  return items
    .filter((r) => picked.has(r.seq))
    .map((r) => JSON.stringify(r))
    .join("\n");
}

function download(name: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text + "\n"], { type: "application/x-ndjson" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

export function SelectionBar(props: {
  capture: CaptureInfo;
  items: CapturedItem[];
  picked: Set<number>;
  clear: () => void;
}): JSX.Element | null {
  const { capture, items, picked } = props;
  if (picked.size === 0) {
    return null;
  }
  return (
    <div class="selection-bar">
      <b>{picked.size} selected</b>
      <button
        class="primary"
        onClick={() => void openInComposer({ capture: capture.id, seqs: [...picked] })}
      >
        Edit & resend
      </button>
      <button
        onClick={() => {
          download(`${capture.id}-selected.jsonl`, toJSONL(items, picked));
        }}
      >
        Export JSONL
      </button>
      <button class="ghost" onClick={props.clear}>
        Clear selection
      </button>
    </div>
  );
}
