import { fireEvent, render, screen } from "@testing-library/preact";

import type { ContractResult } from "../lib/contractTypes";
import { Contracts } from "./contracts";

const result: ContractResult = {
  contract: "checkout",
  passed: false,
  items: 3,
  errors: 1,
  warnings: 1,
  rules: [
    {
      name: "HTTP server spans",
      description: "Stable HTTP conventions.",
      signal: "traces",
      severity: "error",
      status: "fail",
      checked: 3,
      failed: 1,
      violations: 12,
      problems: [
        {
          count: 11,
          check: "require",
          field: "attributes.http.route",
          detail: "is required",
          item: "handler",
          service: "checkout",
          seq: 7,
          trace_id: "5b8efff798038103d269b633813fc60e",
        },
        {
          count: 1,
          check: "cardinality",
          field: "attributes.http.route",
          detail: "has 60 distinct values, max 50",
        },
      ],
    },
    {
      name: "no email",
      signal: "traces",
      severity: "warning",
      status: "fail",
      checked: 3,
      failed: 1,
      violations: 1,
      problems: [{ count: 1, check: "forbid", detail: "is not allowed", item: "file item" }],
    },
    {
      name: "spans ok",
      signal: "traces",
      severity: "error",
      status: "pass",
      checked: 3,
      failed: 0,
      violations: 0,
      problems: [],
    },
    {
      name: "logs",
      signal: "logs",
      severity: "error",
      status: "skip",
      checked: 0,
      failed: 0,
      violations: 0,
      problems: [],
    },
  ],
};

const noRegistry = { paths: [], loaded: false, summary: {} };

function stub(
  answer: Response,
  registry: object = noRegistry,
): { url: string; init?: RequestInit }[] {
  const calls: { url: string; init?: RequestInit }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init?: RequestInit) => {
      calls.push({ url, init });
      if (url.includes("/contracts/check")) {
        return Promise.resolve(answer.clone());
      }
      if (url.includes("/contracts/registry")) {
        return Promise.resolve(new Response(JSON.stringify(registry)));
      }
      return Promise.resolve(
        new Response(JSON.stringify({ captures: [{ id: "tail-traces", name: "", tail: true }] })),
      );
    }),
  );
  return calls;
}

describe("Contracts", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it("sends the contract and shows the rules", async () => {
    const calls = stub(new Response(JSON.stringify(result)));
    render(<Contracts signal="traces" />);
    const editor = screen.getByLabelText("Contract");
    fireEvent.input(editor, { target: { value: "rules: []" } });
    fireEvent.click(screen.getByText("Check contract"));
    await screen.findByText("HTTP server spans");
    expect(screen.getByText("failed")).toBeTruthy();
    expect(screen.getByText(/1 error · 1 warning · 3 items/)).toBeTruthy();
    expect(screen.getByText("handler").getAttribute("href")).toBe(
      "#/traces?tab=captures&capture=tail-traces&item=7",
    );
    expect(screen.queryByRole("link", { name: "file item" })).toBeNull();
    expect(screen.getByText(/file item/)).toBeTruthy();
    expect(screen.getByText(/11 times/)).toBeTruthy();
    expect(screen.getByText("warning")).toBeTruthy();
    expect(screen.getByText("skip")).toBeTruthy();
    const post = calls.find((c) => c.init?.method === "POST");
    const body = JSON.parse((post?.init?.body as string | undefined) ?? "{}") as {
      contract: string;
      capture: string;
    };
    expect(body).toMatchObject({ contract: "rules: []", capture: "tail-traces" });
    expect(localStorage.getItem("osk-contracts")).toContain("rules: []");
  });

  it("keeps the text per signal and resets to the example", () => {
    localStorage.setItem("osk-contracts", JSON.stringify({ logs: "mine" }));
    stub(new Response("{}"));
    render(<Contracts signal="logs" />);
    const editor = screen.getByLabelText<HTMLTextAreaElement>("Contract");
    expect(editor.value).toBe("mine");
    fireEvent.click(screen.getByText("Example"));
    expect(editor.value).toContain("signal: logs");
  });

  it("shows an error", async () => {
    stub(new Response(JSON.stringify({ error: "contract: no rules" }), { status: 400 }));
    render(<Contracts signal="metrics" />);
    fireEvent.click(screen.getByText("Check contract"));
    await screen.findByText(/no rules/);
  });

  it("opens a file", async () => {
    stub(new Response("{}"));
    render(<Contracts signal="profiles" />);
    const input = document.querySelector('input[type="file"]');
    if (!(input instanceof HTMLInputElement)) {
      throw new Error("no file input");
    }
    const file = new File(["name: from-file"], "c.yaml");
    Object.defineProperty(input, "files", { value: [file] });
    fireEvent.change(input);
    const editor = screen.getByLabelText<HTMLTextAreaElement>("Contract");
    await vi.waitFor(() => {
      expect(editor.value).toBe("name: from-file");
    });
  });

  it("adds a registry rule and shows the registry", async () => {
    localStorage.setItem("osk-contracts", JSON.stringify({ metrics: "version: 1\nrules:" }));
    stub(new Response("{}"), {
      paths: ["/etc/semconv/model"],
      loaded: true,
      summary: { files: 2, attributes: 985, templates: 4, metrics: 577, events: 1 },
    });
    render(<Contracts signal="metrics" />);
    await screen.findByText(/985 attributes · 577 metrics · 1 event from 1 path/);
    fireEvent.click(screen.getByText("Registry rule"));
    const editor = screen.getByLabelText<HTMLTextAreaElement>("Contract");
    expect(editor.value).toBe(
      "version: 1\nrules:\n  - name: metrics follow the semantic conventions\n" +
        "    signal: metrics\n    registry: {strict: false}\n",
    );
  });

  it("tells when the proxy has no registry", async () => {
    stub(new Response("{}"));
    render(<Contracts signal="traces" />);
    await screen.findByText(/Set contracts.registries in the config/);
  });
});
