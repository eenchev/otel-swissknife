import { fireEvent, render, screen } from "@testing-library/preact";

import type { SamplingReport } from "../lib/samplingTypes";
import { TailSampling } from "./tailSampling";
import { pick } from "../testPick";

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

describe("TailSampling", () => {
  it("runs the policies and shows the result", async () => {
    const bodies: string[] = [];
    // The bodies of the simulate calls.
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        if (url.endsWith("/sampling")) {
          return Promise.resolve(new Response("{}"));
        }
        if (url.includes("/captures")) {
          return Promise.resolve(
            new Response(JSON.stringify({ captures: [{ id: "c1", name: "errors", tail: false }] })),
          );
        }
        bodies.push(init?.body as string);
        return Promise.resolve(new Response(JSON.stringify(report)));
      }),
    );
    render(<TailSampling />);
    await screen.findByText("errors", { selector: ".select-sizer span" });
    pick(screen.getByLabelText("Capture"), "c1");
    fireEvent.click(screen.getByText("Simulate"));
    await screen.findByText(/Kept 1 of 2 traces/);
    expect(screen.getByText("GET /pay").getAttribute("href")).toBe("#/trace?id=abc");
    expect(screen.getByText("no root span in the capture")).toBeTruthy();
    expect(screen.getByText("policy limit is not simulated")).toBeTruthy();
    fireEvent.click(screen.getByText("Kept"));
    await screen.findByText(/Kept 1 of 2 traces/);
    const sent = bodies.map((b) => JSON.parse(b) as { capture: string; only: string });
    expect(sent[0]?.capture).toBe("c1");
    expect(sent[sent.length - 1]?.only).toBe("sampled");
  });

  it("shows an error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          url.includes("/captures") || url.endsWith("/sampling")
            ? new Response("{}", { status: url.endsWith("/sampling") ? 200 : 500 })
            : new Response(JSON.stringify({ error: "invalid YAML" }), { status: 400 }),
        ),
      ),
    );
    render(<TailSampling />);
    fireEvent.click(screen.getByText("Simulate"));
    await screen.findByText(/invalid YAML/);
  });
});
