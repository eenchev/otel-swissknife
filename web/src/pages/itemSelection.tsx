// The items picked in the list, and the actions on all of them at once.
import type { JSX } from "preact";

import { openInComposer } from "../lib/compose";
import type { CaptureInfo } from "../lib/types";

/** exportHref is the JSON lines download of the picked items. */
export function exportHref(capture: string, picked: Set<number>): string {
  const seq = [...picked].sort((a, b) => b - a).join(",");
  return `/api/v1/captures/${encodeURIComponent(capture)}/export?seq=${seq}`;
}

export function SelectionBar(props: {
  capture: CaptureInfo;
  picked: Set<number>;
  clear: () => void;
}): JSX.Element | null {
  const { capture, picked } = props;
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
          const a = document.createElement("a");
          a.href = exportHref(capture.id, picked);
          a.download = `${capture.id}-selected.jsonl`;
          a.click();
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
