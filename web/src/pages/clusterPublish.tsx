// On Main, the pipeline pages publish the cluster-wide desired settings:
// they keep the version that they loaded, change one field, publish with
// that version, and show what each ingestor did (docs/cluster.md).
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { api, APIError } from "../lib/api";
import type { Desired, DesiredView } from "../lib/clusterTypes";
import { onMain } from "../lib/features";
import { usePoll } from "../lib/hooks";
import { States } from "./clusterSettings";
import { STATUS_POLL } from "./clusterShared";

/** The cluster-wide settings that a page loaded, with their version. */
export type ClusterBase = Pick<Desired, "version" | "settings">;

/** staleText tells the user that someone else published first. */
export const staleText =
  "Someone published other cluster settings first. The page reloaded them: apply your change again.";

/** useClusterBase loads the cluster-wide settings on Main (null elsewhere). */
export function useClusterBase(main: boolean): [ClusterBase | null, () => Promise<ClusterBase>] {
  const [base, setBase] = useState<ClusterBase | null>(null);
  const load = async (): Promise<ClusterBase> => {
    const v = await api<DesiredView>("/cluster/settings");
    const b = { version: v.cluster.version, settings: v.cluster.settings };
    setBase(b);
    return b;
  };
  useEffect(() => {
    if (main) {
      load().catch(() => undefined);
    }
  }, [main]);
  return [base, load];
}

/**
 * publishField publishes base with one field changed and returns the new
 * version. It returns null when the version is stale (HTTP 409).
 */
export async function publishField(
  base: ClusterBase,
  field: "processors" | "sampling",
  value: unknown,
): Promise<number | null> {
  try {
    const d = await api<Desired>("/cluster/settings", {
      method: "PUT",
      body: { version: base.version, settings: { ...base.settings, [field]: value } },
    });
    return d.version;
  } catch (e) {
    if (e instanceof APIError && e.status === 409) {
      return null;
    }
    throw e;
  }
}

/** PublishState shows what each ingestor did with a published version. */
export function PublishState({ version }: { version: number }): JSX.Element | null {
  const [v] = usePoll(() => api<DesiredView>("/cluster/settings"), [version], STATUS_POLL);
  const rows = v?.ingestors ?? [];
  const n = (s: string): number => rows.filter((c) => c.state === s).length;
  const done = n("applied");
  const rejected = n("rejected");
  const text =
    rows.length === 0
      ? `Published version ${String(version)}. No ingestor runs.`
      : `Published version ${String(version)}: applied on ${String(done)} of ${String(rows.length)} ingestors` +
        (rejected > 0 ? `, rejected on ${String(rejected)}` : "") +
        (n("pending") > 0 ? `, ${String(n("pending"))} pending` : "") +
        (n("offline") > 0 ? `, ${String(n("offline"))} offline` : "") +
        ".";
  return (
    <div class="card pad stack tight" role="status">
      <div class={rejected > 0 ? "bad-text" : undefined}>{text}</div>
      {rows.length > 0 && <States rows={rows} />}
    </div>
  );
}

/** A page's publish on Main: main is false outside Main. */
export interface MainPublish {
  main: boolean;
  published: number | null;
  /** publish returns an error text, or null when it published. */
  publish: (value: unknown) => Promise<string | null>;
}

/** useMainPublish publishes one field of the cluster settings on Main. */
export function useMainPublish(field: "processors" | "sampling"): MainPublish {
  const main = onMain();
  const [base, load] = useClusterBase(main);
  const [published, setPublished] = useState<number | null>(null);
  const publish = async (value: unknown): Promise<string | null> => {
    if (!base) {
      return "The cluster settings are not loaded yet.";
    }
    const v = await publishField(base, field, value);
    await load();
    if (v === null) {
      return staleText;
    }
    setPublished(v);
    return null;
  };
  return { main, published, publish };
}
