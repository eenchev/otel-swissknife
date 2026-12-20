import { fireEvent, render, screen } from "@testing-library/preact";

import { EXAMPLE, ForwardSampling, policyList, simSections, toBody } from "./forwardSampling";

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
    render(<ForwardSampling />);
    await screen.findByText("off");
    fireEvent.input(screen.getByLabelText(/Head sampling/), { target: { value: "25" } });
    fireEvent.input(screen.getByLabelText(/decision wait/i), { target: { value: "5s" } });
    expect(screen.queryByRole("checkbox")).toBeNull();
    fireEvent.click(screen.getByText("Example"));
    fireEvent.click(screen.getByRole("button", { name: "Apply to forwarding" }));
    await screen.findByText(/Applied/);
    expect(screen.getByText("on")).toBeTruthy();
    expect(screen.getByText(/7 waiting/)).toBeTruthy();
    expect(JSON.parse(puts[0] ?? "{}")).toEqual({
      head: { sampling_percentage: 25 },
      tail: { decision_wait: "5s", policies_yaml: EXAMPLE },
    });
  });

  it("opens the simulation with the draft", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({})))),
    );
    render(<ForwardSampling />);
    await screen.findByText("off");
    fireEvent.input(screen.getByLabelText(/Head sampling/), { target: { value: "50" } });
    fireEvent.click(screen.getByRole("button", { name: "Simulate this change" }));
    expect(location.hash).toBe("#/pipeline?stage=simulate");
    expect(sessionStorage.getItem("osk-sim-draft")).toContain("sampling_percentage: 50");
  });

  it("reads the policies of the editor", () => {
    expect(policyList(EXAMPLE)).toHaveLength(3);
    expect(policyList("- name: a")).toEqual([{ name: "a" }]);
    expect(policyList("receivers: {}")).toEqual([]);
    expect(policyList("[")).toEqual([]);
    expect(simSections({ head: "", wait: "2s" }, "- name: a")).toEqual({
      sampling: { tail: { decision_wait: "2s", policies: [{ name: "a" }] } },
    });
  });

  it("sends an empty body when both stages are off (no percentage, no policies)", () => {
    expect(toBody({ head: " ", wait: "1s" }, " \n")).toEqual({});
  });
});
