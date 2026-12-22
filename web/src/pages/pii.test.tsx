import { fireEvent, render, screen } from "@testing-library/preact";

import { PII, type PIIReport } from "./pii";

const report: PIIReport = {
  scanned: 9,
  overflow: 1,
  findings: [
    {
      kind: "email",
      level: "medium",
      where: "span",
      key: "user.email",
      example: "j****m",
      services: ["checkout"],
      count: 3,
      last_seen: new Date().toISOString(),
    },
  ],
};

describe("PII", () => {
  it("tells that Main hides the findings before a clear", async () => {
    const cleared = { ...report, reset_at: new Date().toISOString() };
    vi.stubGlobal("fetch", () => Promise.resolve(new Response(JSON.stringify(cleared))));
    render(<PII signal="traces" live={false} />);
    await screen.findByText(/Cleared on Main/);
    expect(screen.getByText(/does not resolve an issue/)).toBeTruthy();
  });

  it("lists the findings and redacts one", async () => {
    const posts: string[] = [];
    let added = true;
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) => {
        if (init?.method === "POST") {
          posts.push(init.body as string);
          const r = { step: { name: "redact email in span user.email" }, added };
          added = false;
          return Promise.resolve(new Response(JSON.stringify(r)));
        }
        return Promise.resolve(new Response(JSON.stringify(report)));
      }),
    );
    render(<PII signal="traces" live={false} />);
    await screen.findByText("user.email");
    expect(screen.getByText("e-mail")).toBeTruthy();
    expect(screen.getByText(/1 more not listed/)).toBeTruthy();
    fireEvent.click(screen.getByText("Redact"));
    await screen.findByText(/Added the step/);
    fireEvent.click(screen.getByText("Redact"));
    await screen.findByText(/is already there/);
    expect(JSON.parse(posts[0] ?? "{}")).toEqual({
      signal: "traces",
      where: "span",
      key: "user.email",
      kind: "email",
    });
    fireEvent.click(screen.getByText("Clear"));
  });

  it("shows the state of the ingestors after a redact on Main", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        let body: unknown = report;
        if (init?.method === "POST") {
          body = {
            step: { name: "redact email in span user.email" },
            added: true,
            revision: "8117cfab0434",
          };
        } else if (url.includes("/cluster/settings")) {
          body = {
            cluster: { version: 4, settings: {} },
            instances: [{ instance: "ing-a", state: "applied", want_revision: "8117cfab0434" }],
          };
        }
        return Promise.resolve(new Response(JSON.stringify(body)));
      }),
    );
    render(<PII signal="traces" live={false} />);
    fireEvent.click(await screen.findByText("Redact"));
    await screen.findByText(/Published revision 8117cfab: applied on 1 of 1 ingestors/);
  });

  it("shows a redact error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) =>
        Promise.resolve(
          init?.method === "POST"
            ? new Response(JSON.stringify({ error: "cannot redact" }), { status: 400 })
            : new Response(JSON.stringify(report)),
        ),
      ),
    );
    render(<PII signal="traces" live={false} />);
    fireEvent.click(await screen.findByText("Redact"));
    await screen.findByText(/cannot redact/);
  });
});
