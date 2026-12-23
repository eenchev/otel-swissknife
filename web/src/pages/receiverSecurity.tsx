// The security line and the CORS fields of a receiver card.
import type { JSX } from "preact";
import { useState } from "preact/hooks";
import { Lock } from "../components/popover";
import { inputValue } from "../lib/hooks";
import { shortDuration } from "../lib/format";
import type { CORS } from "../lib/receiverTypes";
import type { ReceiverStatus } from "../lib/types";

/** securityText is the protection that the config file sets, or "" for none. */
export function securityText(r: ReceiverStatus): string {
  const s = r.security;
  if (!s) {
    return "";
  }
  const parts = [
    s.mtls ? "mTLS (client certificates)" : s.tls ? "TLS" : "",
    s.tokens > 0 ? "bearer token" : "",
  ];
  return parts.filter(Boolean).join(" + ");
}

/** loopback reports whether an address only takes connections from this computer. */
export function loopback(addr: string): boolean {
  return /^(127\.|\[::1\]|\[::ffff:127\.|(?:[^:/]+\.)?localhost\.?(:|$))/i.test(addr);
}

/**
 * SecurityLine shows the authentication of a receiver. Set: grey, from the
 * config file. Not set: a warning, because anyone who can reach the port can
 * send data.
 */
export function SecurityLine({ r, udp }: { r: ReceiverStatus; udp: boolean }): JSX.Element {
  const s = r.security;
  const auth = Boolean(s && (s.mtls || s.tokens > 0));
  if (auth) {
    return (
      <div class="receiver-security set">
        Authentication: {securityText(r)}
        <Lock />
      </div>
    );
  }
  const hint = udp
    ? "UDP has no authentication."
    : "Set tokens or tls.client_ca_file for this receiver in the config file.";
  // A loopback address is no warning: only this computer can reach it.
  if (loopback(r.address ?? r.config.listen)) {
    return (
      <div class="receiver-security set">
        No authentication: only programs on this computer can reach this loopback address.
      </div>
    );
  }
  const who = "Anyone who can reach this port can send data.";
  return (
    <div class="receiver-security open" role="note">
      <strong>Unauthenticated.</strong> {who} {hint}
      {s?.tls ? " The connection uses TLS." : ""}
    </div>
  );
}

const split = (v: string): string[] =>
  v
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

/** useCORS keeps the CORS fields; body() is the value to send, or undefined for none. */
export function useCORS(c?: CORS): { fields: JSX.Element; body: () => CORS | undefined } {
  const [origins, setOrigins] = useState((c?.allowed_origins ?? []).join(", "));
  const [headers, setHeaders] = useState((c?.allowed_headers ?? []).join(", "));
  const [age, setAge] = useState(c?.max_age ? shortDuration(c.max_age) : "");
  const body = (): CORS | undefined =>
    split(origins).length === 0
      ? undefined
      : {
          allowed_origins: split(origins),
          allowed_headers: split(headers),
          max_age: age.trim() || undefined,
        };
  const fields = (
    <details class="advanced" open={Boolean(c)}>
      <summary>CORS for browser apps</summary>
      <div class="form-grid">
        <label class="field">
          Allowed origins
          <input
            placeholder="https://app.example.com, or *"
            value={origins}
            onInput={(e) => {
              setOrigins(inputValue(e));
            }}
          />
        </label>
        <label class="field">
          Extra allowed headers
          <input
            placeholder="X-Tenant"
            value={headers}
            onInput={(e) => {
              setHeaders(inputValue(e));
            }}
          />
        </label>
        <label class="field">
          Preflight cache
          <input
            placeholder="10m"
            value={age}
            onInput={(e) => {
              setAge(inputValue(e));
            }}
          />
        </label>
      </div>
    </details>
  );
  return { fields, body };
}
