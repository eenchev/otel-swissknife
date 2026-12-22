// The Flame graph view of the Profiles page: the stacks of the profiles in
// the live tail, for one sample type, merged into one flame graph.
import type { JSX } from "preact";
import { useMemo, useState } from "preact/hooks";

import { captureOr, CapturePicker, useCaptureList } from "../components/capturePicker";
import { ErrorBanner, Loading, Seg } from "../components/ui";
import { api } from "../lib/api";
import { type ProfileFlame as Answer, buildTree } from "../lib/flame";
import { fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import { type Mode, ProfileView } from "./profileView";

// flameURL is the API path of the flame graph of all items or of one item.
export function flameURL(sampleType: string, capture?: string, seq?: number): string {
  const q = new URLSearchParams({ sample_type: sampleType });
  if (capture) {
    q.set("capture", capture);
  }
  if (seq) {
    q.set("seq", String(seq));
  }
  return "/profiles/flame?" + q.toString();
}

export function ProfileFlame(props: { live: boolean }): JSX.Element {
  const [want, setWant] = useState("");
  const [chosen, setCapture] = useState("");
  const [captures] = useCaptureList("profiles", props.live);
  const capture = captureOr(chosen, "tail-profiles", captures);
  const [ans, err] = usePoll(
    () => api<Answer>(flameURL(want, capture)),
    [want, capture],
    5000,
    props.live,
  );
  const root = useMemo(() => buildTree(ans?.frames ?? []), [ans]);
  if (!ans) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const options = ans.sample_types.map((t) => [t, t] as const);
  return (
    <div class="card">
      <div class="spread">
        <div class="inline">
          <CapturePicker captures={captures} value={capture} onChange={setCapture} />
          <h2>
            {fmtNum(ans.profiles)} profiles · {ans.sample_type || "no samples"}
          </h2>
        </div>
        {options.length > 1 && (
          <Seg options={options} value={ans.sample_type} onChange={setWant} label="Sample type" />
        )}
      </div>
      {ans.profiles === 0 ? (
        <div class="empty">No profiles yet.</div>
      ) : (
        <ProfileView root={root} sampleType={ans.sample_type} />
      )}
    </div>
  );
}

// ItemFlame is the flame graph of one captured profile, in the detail panel.
export function ItemFlame(props: { capture: string; seq: number; initial?: Mode }): JSX.Element {
  const { capture, seq } = props;
  const [ans, err] = usePoll(
    () => api<Answer>(flameURL("", capture, seq)),
    [capture, seq],
    5000,
    false,
  );
  const root = useMemo(() => buildTree(ans?.frames ?? []), [ans]);
  let body: JSX.Element;
  if (ans) {
    body = (
      <ProfileView root={root} sampleType={ans.sample_type} initial={props.initial ?? "flame"} />
    );
  } else {
    body = err ? <ErrorBanner text={err} /> : <Loading />;
  }
  return <div class="mt-3">{body}</div>;
}
