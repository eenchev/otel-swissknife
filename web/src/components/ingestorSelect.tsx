// IngestorSelect chooses the ingestor that the pipeline pages of Main show.
// A change must name its ingestor, so it selects the first one by itself.
import type { JSX } from "preact";
import { useCallback, useEffect, useState } from "preact/hooks";

import { api } from "../lib/api";
import type { InstancePage } from "../lib/clusterTypes";
import { MAIN_POLL, usePoll } from "../lib/hooks";
import { pipelineIngestor, setPipelineIngestor } from "../lib/features";
import { Select } from "./select";

/** useIngestor is the selected ingestor of the pages of Main, and its setter. */
export function useIngestor(): [string, (id: string) => void] {
  const [ing, setIng] = useState(pipelineIngestor());
  const pick = useCallback((v: string): void => {
    setPipelineIngestor(v);
    setIng(v);
  }, []);
  return [ing, pick];
}

export function IngestorSelect(props: {
  label: string;
  value: string;
  set: (v: string) => void;
  live: boolean;
  /** hint shows after the list, when an ingestor runs. */
  hint?: JSX.Element;
}): JSX.Element {
  const [page] = usePoll(
    () => api<InstancePage>("/cluster/instances?role=ingestor&current=true&limit=500"),
    [],
    2 * MAIN_POLL,
    props.live,
  );
  const ids = (page?.instances ?? [])
    .filter((i) => i.health !== "offline")
    .map((i) => i.instance_id);
  const first = ids[0] ?? "";
  const { value, set } = props;
  useEffect(() => {
    if (!value && first) {
      set(first);
    }
  }, [value, first, set]);
  return (
    <>
      <span>{props.label}</span>
      <Select
        aria-label="Ingestor"
        value={value}
        options={ids.map((id) => ({ value: id, label: id }))}
        onChange={set}
        disabled={ids.length === 0}
      />
      {ids.length === 0 ? <span class="hint">No ingestor is running.</span> : props.hint}
    </>
  );
}
