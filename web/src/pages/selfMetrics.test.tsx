import { fireEvent, render, screen } from "@testing-library/preact";

import { type MetricGroup, SelfMetricsCard, groupsBody } from "./selfMetrics";

const groups: MetricGroup[] = [
  { name: "core", default: true, always: true, help: "Always.", enabled: true },
  { name: "pii", default: true, help: "PII.", enabled: true },
  { name: "destination_histograms", default: false, help: "Hists.", enabled: true },
];

describe("self-metric groups", () => {
  it("sends only the groups that are not at their default", () => {
    expect(groupsBody(groups)).toEqual({ groups: { destination_histograms: true } });
  });

  it("turns a group off", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        return Promise.resolve(new Response(JSON.stringify({ groups })));
      }),
    );
    render(<SelfMetricsCard live={false} />);
    await screen.findByText("pii");
    const boxes = screen.getAllByRole<HTMLInputElement>("checkbox");
    expect(boxes[0]?.disabled).toBe(true);
    const second = boxes[1];
    if (!second) throw new Error("no second box");
    fireEvent.click(second);
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "PUT")).toBe(true);
    });
    const put = calls.find((c) => c.init?.method === "PUT");
    expect(JSON.parse((put?.init?.body as string | undefined) ?? "{}")).toEqual({
      groups: { pii: false, destination_histograms: true },
    });
  });
});
