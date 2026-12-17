// Optional batching of a destination: limits and timeout.
import type { JSX } from "preact";

import { Check } from "../components/ui";
import { inputValue } from "../lib/hooks";
import type { Batch } from "../lib/batchTypes";

// cleanBatch drops empty limits (the proxy uses its defaults); undefined
// when batching was never set.
export function cleanBatch(b: Batch | undefined): Batch | undefined {
  if (!b) {
    return undefined;
  }
  const out: Batch = { enabled: b.enabled };
  if (Number(b.max_items) > 0) {
    out.max_items = Number(b.max_items);
  }
  if (b.max_bytes) {
    out.max_bytes = b.max_bytes;
  }
  if (b.timeout) {
    out.timeout = b.timeout;
  }
  return out;
}

export function BatchFields(props: {
  batch: Batch | undefined;
  onChange: (b: Batch) => void;
}): JSX.Element {
  const b = props.batch ?? { enabled: false };
  const set = (p: Partial<Batch>): void => {
    props.onChange({ ...b, ...p });
  };
  return (
    <div>
      <Check
        checked={b.enabled}
        onChange={(enabled) => {
          set({ enabled });
        }}
      >
        batch requests (send several requests as one)
      </Check>
      {b.enabled && (
        <div class="form-grid" style={{ marginTop: "8px" }}>
          <label class="field">
            Max items
            <input
              type="number"
              value={b.max_items ?? ""}
              placeholder="8192"
              onInput={(e) => {
                set({ max_items: Number(inputValue(e)) || undefined });
              }}
            />
          </label>
          <label class="field">
            Max size
            <input
              value={b.max_bytes ?? ""}
              placeholder="4MiB"
              onInput={(e) => {
                set({ max_bytes: inputValue(e) });
              }}
            />
          </label>
          <label class="field">
            Timeout
            <input
              value={b.timeout ?? ""}
              placeholder="500ms"
              onInput={(e) => {
                set({ timeout: inputValue(e) });
              }}
            />
          </label>
          <div class="hint" style={{ gridColumn: "1 / -1" }}>
            A batch goes when it has max items or max size, or after the timeout. Limits: 1 to
            1000000 items, 1KiB to 64MiB, 1ms to 1m. In primary mode, clients wait up to the timeout
            and get the answer to the whole batch.
          </div>
        </div>
      )}
    </div>
  );
}
