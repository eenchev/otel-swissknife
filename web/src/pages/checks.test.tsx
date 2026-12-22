import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { CheckReport } from "../lib/types";
import { Checks, LIMITS_HREF } from "./checks";
import { LimitsForm, toLimits } from "./limitsForm";

const report: CheckReport = {
  checked: 12,
  overflow: 0,
  issues: [
    {
      rule: "wrong_type",
      level: "error",
      where: "span",
      subject: "http.response.status_code",
      detail: "should be int, got string",
      example: "GET /pay",
      services: ["checkout"],
      count: 3,
      first_seen: new Date().toISOString(),
      last_seen: new Date().toISOString(),
    },
    {
      rule: "too_many_series",
      level: "limit",
      where: "metric",
      subject: "http.requests",
      detail: "over the limit of 1000 series in 1 hour",
      cause: "user_id",
      max: 1001,
      example: "http.requests",
      services: ["checkout"],
      count: 1,
      first_seen: new Date().toISOString(),
      last_seen: new Date().toISOString(),
    },
  ],
};

describe("Checks", () => {
  it("lists the issues", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(report)))),
    );
    render(<Checks signal="traces" live={false} />);
    await waitFor(() => {
      expect(screen.getByText("http.response.status_code")).toBeTruthy();
    });
    expect(screen.getByText("wrong type")).toBeTruthy();
    expect(screen.getByText("too many series")).toBeTruthy();
    expect(screen.getByText("user_id")).toBeTruthy();
    expect(screen.getByText(/12 items checked/)).toBeTruthy();
    expect(screen.getByText("Set the backend limits").closest("a")?.getAttribute("href")).toBe(
      LIMITS_HREF,
    );
  });
});

describe("LimitsForm", () => {
  it("loads, edits and applies the limits", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        const body =
          init?.method === "PUT" ? init.body : JSON.stringify({ max_request_size: "4MiB" });
        return Promise.resolve(new Response(body as string));
      }),
    );
    render(<LimitsForm />);
    const input = await screen.findByDisplayValue("4MiB");
    expect(input).toBeTruthy();
    const labels = screen.getByLabelText<HTMLInputElement>(/Max data point attributes/);
    fireEvent.input(labels, { target: { value: "27" } });
    fireEvent.click(screen.getByText("Apply"));
    await screen.findByText(/Limits applied/);
    const put = calls.find((c) => c.init?.method === "PUT");
    expect(JSON.parse(put?.init?.body as string)).toEqual({
      max_request_size: "4MiB",
      max_metric_labels: 27,
    });
  });

  it("scrolls to the form for the link of the Checks lens", async () => {
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView");
    location.hash = LIMITS_HREF;
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response("{}"))),
    );
    render(<LimitsForm />);
    await waitFor(() => {
      expect(scroll).toHaveBeenCalled();
    });
    expect(document.activeElement?.tagName).toBe("INPUT");
    location.hash = "";
    scroll.mockRestore();
  });

  it("turns empty fields off", () => {
    const d = { ...toDraftEmpty(), max_attributes: " " };
    expect(toLimits(d)).toEqual({});
  });
});

function toDraftEmpty(): Parameters<typeof toLimits>[0] {
  return {
    max_request_size: "",
    max_attribute_name_length: "",
    max_attribute_value_length: "",
    max_attributes: "",
    max_metric_labels: "",
    max_log_body_size: "",
    max_metric_series: "",
    max_attribute_values: "",
  };
}
