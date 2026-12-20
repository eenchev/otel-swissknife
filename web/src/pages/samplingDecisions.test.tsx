import { fireEvent, render, screen } from "@testing-library/preact";

import type { SamplingReport } from "../lib/samplingTypes";
import { SamplingDecisions } from "./samplingDecisions";

const report: SamplingReport = {
  traces: 2,
  spans: 3,
  sampled_traces: 1,
  sampled_spans: 2,
  policies: [{ name: "errors", type: "status_code", decisions: { sampled: 1, not_sampled: 1 } }],
  warnings: ["policy limit is not simulated"],
  items: [
    {
      trace_id: "abc",
      service: "checkout",
      root: "GET /pay",
      spans: 2,
      duration_ms: 1500,
      sampled: true,
      partial: false,
      decisions: ["sampled"],
    },
    {
      trace_id: "def",
      service: "",
      root: "",
      spans: 1,
      duration_ms: 3,
      sampled: false,
      partial: true,
      decisions: ["not_sampled"],
    },
  ],
};

describe("SamplingDecisions", () => {
  it("shows the policies and filters the traces", () => {
    render(<SamplingDecisions rep={report} />);
    expect(screen.getByText(/kept 1 of 2 traces/)).toBeTruthy();
    expect(screen.getByText("policy limit is not simulated")).toBeTruthy();
    expect(screen.getByText("GET /pay")).toBeTruthy();
    expect(screen.getByText("no root span in the capture")).toBeTruthy();
    fireEvent.click(screen.getByText("Kept"));
    expect(screen.queryByText("no root span in the capture")).toBeNull();
    fireEvent.click(screen.getByText("Not kept"));
    expect(screen.queryByText("GET /pay")).toBeNull();
  });
});
