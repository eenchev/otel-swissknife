import { fireEvent, render, screen } from "@testing-library/preact";

import { setMain } from "../lib/features";
import { EXAMPLE, ForwardSampling, configBody, policyList, toBody } from "./forwardSampling";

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
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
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
    const collector = "processors: {batch: {}, tail_sampling/x: {policies: [{name: b}]}}";
    expect(policyList(collector)).toEqual([{ name: "b" }]);
    expect(configBody({ head: "", wait: "2s" }, "- name: a")).toEqual({
      tail: { decision_wait: "2s", policies: [{ name: "a" }] },
    });
  });

  it("sends an empty body when both stages are off (no percentage, no policies)", () => {
    expect(toBody({ head: " ", wait: "1s" }, " \n")).toEqual({});
  });

  it("keeps the settings that the form does not show", () => {
    const cur = {
      head: { sampling_percentage: 5, hash_salt: "s" },
      tail: { decision_wait: "1s", num_traces: 7, policies_yaml: "old" },
    };
    const d = { head: "10", wait: "2s" };
    expect(toBody(d, "- name: a", cur)).toEqual({
      head: { sampling_percentage: 10, hash_salt: "s" },
      tail: { decision_wait: "2s", num_traces: 7, policies_yaml: "- name: a" },
    });
    expect(configBody(d, "- name: a", cur).tail).toEqual({
      decision_wait: "2s",
      num_traces: 7,
      policies: [{ name: "a" }],
    });
  });

  it("does not send a percentage that is not a number", async () => {
    const fetched = vi.fn((_url: string, _init?: RequestInit) =>
      Promise.resolve(new Response(JSON.stringify({}))),
    );
    vi.stubGlobal("fetch", fetched);
    render(<ForwardSampling />);
    await screen.findByText("off");
    fireEvent.input(screen.getByLabelText(/Head sampling/), { target: { value: "10%" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    expect(await screen.findByText("sampling_percentage must be a number")).toBeTruthy();
    expect(fetched.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);
  });

  it("publishes the policies as a list on Main", async () => {
    setMain(true);
    const puts: string[] = [];
    vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
      if (init?.method === "PUT") {
        puts.push(init.body as string);
      }
      const body = url.includes("/cluster/settings")
        ? {
            version: 3,
            revision: "8117cfab0434",
            cluster: { version: 3, settings: {} },
            overrides: {},
            instances: [],
          }
        : {};
      return Promise.resolve(new Response(JSON.stringify(body)));
    });
    render(<ForwardSampling />);
    await screen.findByText("off");
    fireEvent.click(screen.getByText("Example"));
    await vi.waitFor(async () => {
      // Until the page has the version of the cluster settings, Apply says so.
      fireEvent.click(screen.getByRole("button", { name: "Apply" }));
      await screen.findByText(/Published revision/, undefined, { timeout: 100 });
    });
    const sent = JSON.parse(puts[0] ?? "{}") as { settings: { sampling: { tail: object } } };
    expect(sent.settings.sampling.tail).toEqual({
      decision_wait: "10s",
      policies: policyList(EXAMPLE),
    });
    setMain(false);
  });
});
