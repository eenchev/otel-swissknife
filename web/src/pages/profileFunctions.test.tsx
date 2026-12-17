import { fireEvent, render, screen } from "@testing-library/preact";

import type { ProfileFunctions as Answer } from "../lib/profileTypes";
import { fmtValue, ProfileFunctions } from "./profileFunctions";

const answer: Answer = {
  capture: "tail-profiles",
  sample_type: "cpu/nanoseconds",
  sample_types: ["cpu/nanoseconds", "alloc_space/bytes"],
  profiles: 3,
  functions: [
    { function: "parseJSON", self: 30_000_000, total: 30_000_000 },
    { function: "main", self: 0, total: 40_000_000 },
  ],
};

describe("ProfileFunctions", () => {
  it("lists the functions and changes the sample type", async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) => {
        urls.push(url);
        return Promise.resolve(new Response(JSON.stringify(answer)));
      }),
    );
    render(<ProfileFunctions live={false} />);
    await screen.findByText("parseJSON");
    expect(screen.getByText(/3 captured profiles/)).toBeTruthy();
    expect(screen.getAllByText("100.0%").length).toBe(2);
    expect(screen.getByText("40.0 ms")).toBeTruthy();
    fireEvent.click(screen.getByText("alloc_space/bytes"));
    await vi.waitFor(() => {
      expect(urls.some((u) => u.includes("sample_type=alloc_space%2Fbytes"))).toBe(true);
    });
  });

  it("says when there are no profiles", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify({ ...answer, sample_types: [], functions: [], profiles: 0 })),
        ),
      ),
    );
    render(<ProfileFunctions live={false} />);
    await screen.findByText("No profiles yet.");
  });
});

describe("fmtValue", () => {
  it("writes the unit", () => {
    expect(fmtValue(2_500_000_000, "cpu/nanoseconds")).toBe("2.50 s");
    expect(fmtValue(5, "samples/count")).toBe("5");
    expect(fmtValue(2048, "alloc_space/bytes")).toMatch(/KiB|KB/);
  });
});
