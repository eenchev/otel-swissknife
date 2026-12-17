import { defaultOptions, sendBody, targetText } from "./sendOptions";

const ed = { signal: "traces" as const, text: "{}", origin: "composer" };

describe("send options", () => {
  it("sends to one chosen destination", () => {
    const o = { ...defaultOptions(false), dest: "prod" };
    expect(targetText(o)).toBe('destination "prod"');
    expect(sendBody(ed, o)).toMatchObject({ route: "direct", target: { destination: "prod" } });
  });

  it("has no ad-hoc endpoints: a destination must be chosen", () => {
    const o = { ...defaultOptions(true), service: "svc" };
    expect(targetText(o)).toBe("no destination (choose one)");
    expect(sendBody(ed, o)).toMatchObject({
      edits: { shift_to_now: true, new_ids: false, set_resource: { "service.name": "svc" } },
      target: { destination: "" },
    });
  });

  it("goes through the proxy without a target", () => {
    const o = { ...defaultOptions(false), route: "proxy" as const };
    expect(targetText(o)).toBe("the proxy pipeline (all destinations)");
    expect(sendBody(ed, o)).not.toHaveProperty("target");
  });

  it("sends the custom steps only on the direct route", () => {
    const steps = [
      {
        name: "f",
        type: "filter" as const,
        signal: "traces" as const,
        conditions: ["1 == 1", " "],
      },
    ];
    const o = { ...defaultOptions(false), dest: "prod", steps };
    expect(sendBody(ed, o)).toMatchObject({ processors: [{ name: "f", conditions: ["1 == 1"] }] });
    expect(sendBody(ed, { ...o, route: "proxy" })).not.toHaveProperty("processors");
    expect(sendBody(ed, { ...o, steps: [] })).not.toHaveProperty("processors");
  });
});
