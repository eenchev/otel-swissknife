import { fireEvent, render, screen, waitFor } from "@testing-library/preact";

import type { CardDetail, CardOverview } from "../lib/types";
import { Cardinality, count } from "./cardinality";

const metric = {
  name: "http.requests",
  type: "sum",
  points: 50,
  series: 50,
  series_capped: false,
  attributes: 2,
  last_seen: new Date().toISOString(),
};
const ov: CardOverview = { metrics: [metric], dropped: 0, since: new Date().toISOString() };
const detail: CardDetail = {
  ...metric,
  keys: [
    {
      key: "user_id",
      resource: false,
      distinct: 120,
      capped: false,
      top: [{ value: "7", points: 3 }],
    },
    {
      key: "service.name",
      resource: true,
      distinct: 1,
      capped: false,
      top: [{ value: "api", points: 50 }],
    },
  ],
};

describe("Cardinality", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows a metric's attributes and flags the high one", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(new Response(JSON.stringify(url.includes("metric?") ? detail : ov))),
      ),
    );
    render(<Cardinality live={false} />);
    fireEvent.click(await screen.findByText("http.requests"));
    await waitFor(() => {
      expect(screen.getByText("user_id")).toBeTruthy();
    });
    expect(screen.getByText("high")).toBeTruthy();
    expect(screen.getByText("resource")).toBeTruthy();
  });

  it("flags only the attributes over the limit, when it is set", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) => {
        const body = url.includes("metric?") ? detail : ov;
        return Promise.resolve(
          new Response(
            JSON.stringify(url.includes("limits") ? { max_attribute_values: 120 } : body),
          ),
        );
      }),
    );
    render(<Cardinality live={false} />);
    fireEvent.click(await screen.findByText("http.requests"));
    await screen.findByText("user_id");
    await waitFor(() => {
      expect(screen.queryByText("high")).toBeNull();
    });
  });

  it("marks capped counts", () => {
    expect(count(10000, true)).toBe("10.0k+");
    expect(count(3, false)).toBe("3");
  });
});
