// The Data flow card: the live map of the data flows (services → senders →
// receivers → destinations, with the pipelines on request) and its table.
import type { JSX } from "preact";
import { useMemo, useState } from "preact/hooks";

import { Help } from "../components/popover";
import { Check, ErrorBanner, HeadAction, Loading, scrollRegion } from "../components/ui";
import { stageStyle, useViewport, ZoomBar } from "../components/zoom";
import { onMain } from "../lib/features";
import { api } from "../lib/api";
import { fmtNum } from "../lib/format";
import { useAttempt, usePoll } from "../lib/hooks";
import { buildGraph, filterReport, type FlowColumn, type MapReport, matches } from "../lib/pipemap";
import { useMoves } from "./mapDrag";
import { Graph } from "./mapGraph";
import { ColumnFilter, FlowsHead, PipelineList, SignalSelect, TopFlows } from "./pipelineFlows";

const PIPELINES_KEY = "osk-map-pipelines";

// usePipelines is the choice to show the pipelines; the browser keeps it.
function usePipelines(): [boolean, (on: boolean) => void] {
  const [on, set] = useState(() => localStorage.getItem(PIPELINES_KEY) === "1");
  return [
    on,
    (v) => {
      set(v);
      if (v) {
        localStorage.setItem(PIPELINES_KEY, "1");
      } else {
        localStorage.removeItem(PIPELINES_KEY);
      }
    },
  ];
}

export function PipelineMap(props: { live: boolean }): JSX.Element {
  const [signal, setSignal] = useState("");
  const [filter, setFilter] = useState<{ col: FlowColumn | ""; value: string }>({
    col: "",
    value: "",
  });
  // The filter is one control: the signal applies with the role and value.
  const sig = filter.value ? signal : "";
  const [pipelines, setPipelines] = usePipelines();
  const [clearErr, attempt] = useAttempt();
  const [rep, err, reload] = usePoll(
    () => api<MapReport>(sig ? `/map?signal=${sig}` : "/map"),
    [sig],
    2000, // as the Overview, so the health and the counts agree
    props.live,
  );
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const clear = async (): Promise<void> => {
    await api("/map", { method: "DELETE" });
    reload();
  };
  const shown = filterReport(rep, filter.col, filter.value);
  return (
    <div class="card flush">
      <div class="head map-head">
        <h2 class="lead">
          Data flow
          <Help doc="pipeline-map.md">
            {rep.flows.length} flows. A dashed box or line had no items in the last minute.
            {rep.overflow > 0 && ` ${fmtNum(rep.overflow)} items of flows not listed.`}
          </Help>
        </h2>
        <span class="map-toggle">
          <Check checked={pipelines} onChange={setPipelines}>
            Include OTEL Pipeline
          </Check>
        </span>
        <span class="map-filters">
          <ColumnFilter
            signal={<SignalSelect value={signal} set={setSignal} />}
            flows={rep.flows}
            col={filter.col}
            value={filter.value}
            set={(col, value) => {
              setFilter({ col, value });
            }}
          />
        </span>
        <HeadAction
          icon="clear"
          label="Clear"
          title={onMain() ? "Hide the flows last seen before now, on Main only" : undefined}
          onClick={() => {
            attempt(clear);
          }}
        />
      </div>
      <ErrorBanner text={clearErr} />
      {rep.flows.length === 0 ? (
        <div class="empty">No data yet. Point an exporter to a receiver of the proxy.</div>
      ) : (
        <MapBody shown={shown} pipelines={pipelines} />
      )}
    </div>
  );
}

// MapBody is the map with its zoom, then the table of the flows. A click on
// a box shows only its flows.
function MapBody(props: { shown: MapReport; pipelines: boolean }): JSX.Element {
  const { shown, pipelines } = props;
  const [picked, setSelected] = useState<string | undefined>();
  // A pipeline that does not show cannot be the selected box.
  const selected = !pipelines && picked?.startsWith("x:") ? undefined : picked;
  const [all, setAll] = useState(false);
  const [frame, vp] = useViewport();
  const moves = useMoves();
  const { fit } = vp;
  const [was, setWas] = useState(pipelines);
  if (was !== pipelines) {
    setWas(pipelines);
    fit(); // the map changes its size: show all of it
  }
  const g = useMemo(() => buildGraph(shown), [shown]);
  return (
    <>
      <div class="map-scroll" {...scrollRegion("Data flow map")}>
        <div class={"map-frame" + (vp.view.k > 1 ? " zoomed" : "")} ref={frame}>
          <div class={"map-stage" + (vp.smooth ? " smooth" : "")} style={stageStyle(vp.view)}>
            <Graph
              g={g}
              pipelines={pipelines}
              selected={selected}
              moves={moves}
              onSelect={(id) => {
                setSelected(id === selected ? undefined : id);
              }}
            />
          </div>
        </div>
      </div>
      <div class="map-foot">
        <FlowsHead
          selected={selected}
          clear={() => {
            setSelected(undefined);
          }}
        />
        <ZoomBar vp={vp} label="Data flow map" moves={moves} />
      </div>
      <PipelineList pipelines={g.pipelines} open={pipelines} />
      <TopFlows
        rep={shown}
        flows={selected ? shown.flows.filter((f) => matches(f, selected, shown)) : shown.flows}
        all={all}
        setAll={setAll}
      />
    </>
  );
}
