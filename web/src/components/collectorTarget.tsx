// The Collector release that a config is linted for: a distribution and a
// version from the proxy's catalog (docs/collector-compatibility.md). The
// Collector page and the OpAMP remote config share the choice; the browser
// keeps it.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { api } from "../lib/api";
import { Select } from "./select";

export interface Target {
  distribution: string;
  version: string;
}

interface Distribution {
  name: string;
  versions: string[]; // newest first
}

const KEY = "osk-collector-target";

// ValidatorInfo is the Collector binary of otelcol validate, set by the
// proxy's startup flag --otelcol-validate. The UI cannot change it.
export interface ValidatorInfo {
  path: string;
  command: string;
  version: string;
}

interface Targets {
  distributions: Distribution[];
  // validate: the proxy runs with --otelcol-validate.
  validate?: boolean;
  validator?: ValidatorInfo;
}

let cache: Promise<Targets> | null = null;

// loadTargets gets the catalog once per page load.
function loadTargets(): Promise<Targets> {
  cache ??= api<Targets>("/lint/collector/targets").catch(() => {
    cache = null;
    return { distributions: [] };
  });
  return cache;
}

// useValidator gives the Collector binary of otelcol validate, or null
// when the lint cannot run it.
export function useValidator(): ValidatorInfo | null {
  const [info, setInfo] = useState<ValidatorInfo | null>(null);
  useEffect(() => {
    let stale = false;
    void loadTargets().then((t) => {
      if (!stale && t.validate === true) {
        setInfo(t.validator ?? { path: "", command: "otelcol", version: "" });
      }
    });
    return () => {
      stale = true;
    };
  }, []);
  return info;
}

// resetTargets clears the cache, for tests.
export function resetTargets(): void {
  cache = null;
}

function stored(): Target | null {
  try {
    const t = JSON.parse(localStorage.getItem(KEY) ?? "null") as Target | null;
    return t?.distribution && t.version ? t : null;
  } catch {
    return null;
  }
}

// useTarget gives the chosen release (null: any Collector), its setter and
// the catalog.
export function useTarget(): [Target | null, (t: Target | null) => void, Distribution[]] {
  const [target, setTarget] = useState<Target | null>(stored);
  const [dists, setDists] = useState<Distribution[]>([]);
  useEffect(() => {
    let stale = false;
    void loadTargets().then((t) => {
      if (!stale) {
        setDists(t.distributions);
      }
    });
    return () => {
      stale = true;
    };
  }, []);
  const set = (t: Target | null): void => {
    if (t) {
      localStorage.setItem(KEY, JSON.stringify(t));
    } else {
      localStorage.removeItem(KEY);
    }
    setTarget(t);
  };
  // A stored release that the catalog no longer has counts as "any".
  const known =
    target !== null &&
    dists.some((d) => d.name === target.distribution && d.versions.includes(target.version));
  return [dists.length === 0 || known ? target : null, set, dists];
}

// TargetPicker chooses the distribution, then the version.
export function TargetPicker(props: {
  target: Target | null;
  onChange: (t: Target | null) => void;
  dists: Distribution[];
}): JSX.Element | null {
  const { target, dists } = props;
  if (dists.length === 0) {
    return null;
  }
  const dist = dists.find((d) => d.name === target?.distribution);
  return (
    <span class="inline">
      <span class="hint wide-only">Check for</span>
      <Select
        aria-label="Collector distribution"
        title="Check the config for this Collector distribution"
        value={target?.distribution ?? ""}
        options={[
          { value: "", label: "Any Collector" },
          ...dists.map((d) => ({ value: d.name, label: d.name })),
        ]}
        onChange={(v) => {
          const d = dists.find((x) => x.name === v);
          props.onChange(d ? { distribution: d.name, version: d.versions[0] ?? "" } : null);
        }}
      />
      {dist && target && (
        <Select
          aria-label="Collector version"
          title="Check the config for this Collector release"
          value={target.version}
          options={dist.versions.map((v, i) => ({
            value: v,
            label: i === 0 ? `${v} (latest)` : v,
          }))}
          onChange={(v) => {
            props.onChange({ distribution: dist.name, version: v });
          }}
        />
      )}
    </span>
  );
}
