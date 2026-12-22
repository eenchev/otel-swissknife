import type { JSX } from "preact";

import { MANAGED, useManaged } from "../components/managed";
import { Help } from "../components/popover";
import { Seg } from "../components/ui";

const MODES = [
  ["primary", "primary"],
  ["async", "async"],
] as const;

export type Mode = (typeof MODES)[number][0];

const MODE_HINT: Record<Mode, string> = {
  primary:
    "Clients wait for the primary destination and get its answer (errors, partial success, back-pressure). Other destinations get a copy in the background.",
  async: "Clients get OK as soon as the request is queued. Backend errors are only visible here.",
};

/** ResponseMode is the switch for the answer that clients get, with its help behind a ⓘ button. */
export function ResponseMode(props: { mode: Mode; onChange: (m: Mode) => void }): JSX.Element {
  const managed = useManaged("response_mode");
  return (
    <span class="inline">
      <span class="hint">
        Response
        <Help doc="forwarding.md">
          <span>
            <b>primary</b>: {MODE_HINT.primary}
          </span>
          <span>
            <b>async</b>: {MODE_HINT.async}
          </span>
          {managed && <span>{MANAGED}</span>}
        </Help>
      </span>
      <fieldset class="plain" disabled={managed} title={managed ? MANAGED : undefined}>
        <Seg options={MODES} value={props.mode} onChange={props.onChange} label="Response mode" />
      </fieldset>
    </span>
  );
}
