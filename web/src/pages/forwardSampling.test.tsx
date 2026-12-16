import { fireEvent, render, screen } from "@testing-library/preact";

import { ForwardSampling, toBody } from "./forwardSampling";

describe("ForwardSampling", () => {
  it("loads, edits and applies the sampling", async () => {
    const puts: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) => {
        if (init?.method === "PUT") {
          puts.push(init.body as string);
          return Promise.resolve(
            new Response(
              JSON.stringify({
                head: { sampling_percentage: 25 },
                tail: { decision_wait: "5s", policies_yaml: "x" },
                stats: {
                  head_kept_spans: 4,
                  head_dropped_spans: 12,
                  tail_kept_traces: 1,
                  tail_dropped_traces: 2,
                  tail_kept_spans: 3,
                  tail_dropped_spans: 5,
                  tail_buffered: 7,
                },
              }),
            ),
          );
        }
        return Promise.resolve(new Response(JSON.stringify({})));
      }),
    );
    render(<ForwardSampling policies="policies: []" />);
    await screen.findByText("off");
    fireEvent.input(screen.getByLabelText(/Head sampling/), { target: { value: "25" } });
    fireEvent.input(screen.getByLabelText(/Decision wait/), { target: { value: "5s" } });
    fireEvent.click(screen.getByLabelText(/Tail sampling/));
    fireEvent.click(screen.getByText("Apply to forwarding"));
    await screen.findByText(/Applied/);
    expect(screen.getByText("on")).toBeTruthy();
    expect(screen.getByText(/7 waiting/)).toBeTruthy();
    expect(JSON.parse(puts[0] ?? "{}")).toEqual({
      head: { sampling_percentage: 25 },
      tail: { decision_wait: "5s", policies_yaml: "policies: []" },
    });
  });

  it("sends an empty body when both stages are off", () => {
    expect(toBody({ head: " ", tail: false, wait: "1s" }, "p")).toEqual({});
  });
});
