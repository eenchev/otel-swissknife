// The item changes of a simulation: what the draft transforms and filters
// do to each captured item.
import type { JSX } from "preact";

import { Pill, scrollRegion } from "../components/ui";
import type { PreviewItem } from "../lib/processors";
import { attrChanges, changed, summary } from "../lib/processors";

function itemName(it: PreviewItem["before"]): string {
  const n = it.item.name ?? it.item.body ?? "";
  return typeof n === "string" ? n : JSON.stringify(n);
}

function show(v: unknown): string {
  const s = typeof v === "string" ? v : JSON.stringify(v);
  return s.length > 40 ? s.slice(0, 39) + "…" : s;
}

// Changes shows the attributes that the draft added (+), changed (~) or
// removed (−).
function Changes({ it }: { it: PreviewItem }): JSX.Element {
  const ch = attrChanges(it);
  if (!it.after) {
    return <span class="hint">–</span>;
  }
  if (ch.length === 0) {
    return <span class="hint">no attribute changes</span>;
  }
  return (
    <span class="chips">
      {ch.map((c) => {
        if (c.after === undefined) {
          return (
            <span key={c.key} class="chip del mono" title={`removed ${c.key}=${show(c.before)}`}>
              − {c.key}
            </span>
          );
        }
        const sign = c.before === undefined ? "+" : "~";
        return (
          <span
            key={c.key}
            class={"chip mono " + (sign === "+" ? "add" : "mod")}
            title={c.before === undefined ? "added" : `was ${show(c.before)}`}
          >
            {sign} {c.key}={show(c.after)}
          </span>
        );
      })}
    </span>
  );
}

function Row({ it }: { it: PreviewItem }): JSX.Element {
  const diff = changed(it);
  let result: JSX.Element;
  if (it.error) {
    result = <Pill state="error">{it.error}</Pill>;
  } else if (it.dropped) {
    result = <Pill state="warn">dropped</Pill>;
  } else if (diff.length === 0) {
    result = <span class="hint">unchanged</span>;
  } else {
    result = <Pill state="ok">changed: {diff.join(", ")}</Pill>;
  }
  return (
    <tr>
      <td class="num">{it.seq}</td>
      <td class="mono trunc">{itemName(it.before)}</td>
      <td>{result}</td>
      <td class="small">
        <Changes it={it} />
      </td>
    </tr>
  );
}

function Summary({ items }: { items: PreviewItem[] }): JSX.Element {
  const s = summary(items);
  return (
    <div class="hint preview-summary">
      {items.length} items: <b>{s.changed}</b> changed · <b>{s.dropped}</b> dropped ·{" "}
      <b>{s.unchanged}</b> unchanged
      {s.errors > 0 && (
        <>
          {" "}
          · <b class="bad">{s.errors}</b> errors
        </>
      )}
    </div>
  );
}

export function ItemChanges({ items }: { items: PreviewItem[] }): JSX.Element {
  if (items.length === 0) {
    return <div class="empty">No captured items for this signal.</div>;
  }
  return (
    <>
      <Summary items={items} />
      <div class="table-wrap" {...scrollRegion("Item changes")}>
        <table>
          <thead>
            <tr>
              <th class="num">#</th>
              <th>Item</th>
              <th>Result</th>
              <th>Attribute changes</th>
            </tr>
          </thead>
          <tbody>
            {items.map((it) => (
              <Row key={it.seq} it={it} />
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
