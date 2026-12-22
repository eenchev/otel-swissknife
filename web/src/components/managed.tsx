// The settings that an OpAMP server manages are read-only: the server sends
// them, and a change here would be lost (docs/opamp-client.md).
import { type ComponentChildren, createContext, type JSX } from "preact";
import { useContext } from "preact/hooks";

import { Banner } from "./ui";

/** ManagedSections are the sections of the config that an OpAMP server manages. */
export const ManagedSections = createContext<readonly string[]>([]);

/** useManaged tells if an OpAMP server manages the section. */
export function useManaged(section: string): boolean {
  return useContext(ManagedSections).includes(section);
}

/** MANAGED is the short note beside a control that is off. */
export const MANAGED = "Managed by OpAMP: change it on the OpAMP server.";

/** Managed turns off the controls in it, with a note, when an OpAMP server manages the section. */
export function Managed(props: {
  section: string;
  class?: string;
  children: ComponentChildren;
}): JSX.Element {
  const on = useManaged(props.section);
  return (
    <>
      {on && (
        <Banner>
          Managed by OpAMP: change it on the OpAMP server.{" "}
          <a href="#/settings">Show the OpAMP client</a>
        </Banner>
      )}
      <fieldset class={"plain " + (props.class ?? "")} disabled={on}>
        {props.children}
      </fieldset>
    </>
  );
}
