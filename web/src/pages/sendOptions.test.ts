import { defaultOptions, sendBody, targetText } from "./sendOptions";

const ed = { signal: "traces" as const, text: "{}", origin: "composer" };

describe("send options", () => {
  it("sends to one chosen destination", () => {
    const o = { ...defaultOptions(false), dest: "prod" };
    expect(targetText(o)).toBe('destination "prod"');
    expect(sendBody(ed, o)).toMatchObject({ route: "direct", target: { destination: "prod" } });
  });

  it("sends to an ad-hoc endpoint with headers", () => {
    const o = { ...defaultOptions(true), headers: "k: v", service: "svc" };
    expect(targetText(o)).toBe("grpc localhost:4317");
    expect(sendBody(ed, o)).toMatchObject({
      edits: { shift_to_now: true, new_ids: false, set_resource: { "service.name": "svc" } },
      target: { adhoc: { endpoint: "localhost:4317", headers: { k: "v" } } },
    });
  });

  it("goes through the proxy without a target", () => {
    const o = { ...defaultOptions(false), route: "proxy" as const };
    expect(targetText(o)).toBe("the proxy pipeline (all destinations)");
    expect(sendBody(ed, o)).not.toHaveProperty("target");
  });
});
