// ServiceCard sets the resource attributes that name the service of an
// item, for apps that do not set service.name. The Data flow map, the
// breakdown, the capture filters and the insights all use it.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Managed } from "../components/managed";
import { ErrorBanner, Loading } from "../components/ui";
import { api, message } from "../lib/api";
import { onMain } from "../lib/features";
import { inputValue, usePoll } from "../lib/hooks";

interface ServiceSettings {
  service_attributes: string[] | null;
}

/** parseKeys reads a comma-separated list of attribute keys. */
export function parseKeys(text: string): string[] {
  return text
    .split(",")
    .map((k) => k.trim())
    .filter(Boolean);
}

export function ServiceCard({ live }: { live: boolean }): JSX.Element {
  const [data, err, reload] = usePoll(() => api<ServiceSettings>("/settings"), [], 10000, live);
  const [text, setText] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  if (!data) {
    return <div class="card">{err ? <ErrorBanner text={err} /> : <Loading />}</div>;
  }
  const now = (data.service_attributes ?? []).join(", ");
  const value = text ?? now;
  const save = (): void => {
    setError(null);
    api("/settings", { method: "PUT", body: { service_attributes: parseKeys(value) } }).then(
      () => {
        setText(null);
        reload();
      },
      (e: unknown) => {
        setError(message(e));
      },
    );
  };
  return (
    <div class="card">
      <div class="head">
        <h2>
          Service name
          <Help doc="service-attributes.md">
            The resource attributes that name the service of an item, in order. The first attribute
            that a resource has wins. service.name is always the last fallback. Use it for apps that
            put the service name in another attribute.{" "}
            {onMain()
              ? "Main publishes them for all ingestors and analyzers."
              : "Save the config to keep the change."}
          </Help>
        </h2>
      </div>
      <Managed section="service_attributes">
        <form
          class="inline align-end form-line"
          onSubmit={(e) => {
            e.preventDefault();
            save();
          }}
        >
          <label class="field grow">
            Service attributes (comma-separated)
            <input
              class="mono"
              value={value}
              placeholder="service.name"
              onInput={(e) => {
                setText(inputValue(e));
              }}
            />
          </label>
          <button type="submit" disabled={value === now}>
            Apply
          </button>
        </form>
      </Managed>
      <div class="hint mt-2">
        Now:{" "}
        {[...parseKeys(now), "service.name"].filter((k, i, a) => a.indexOf(k) === i).join(" → ")}
      </div>
      <ErrorBanner text={error} />
    </div>
  );
}
