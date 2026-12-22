import { fireEvent, render, screen, within } from "@testing-library/preact";

import type { ProfileFlame as Answer } from "../lib/flame";
import { setMain } from "../lib/features";
import type { CaptureInfo, CapturedItem } from "../lib/types";
import { ItemDetail } from "./itemDetail";
import { flameURL, ItemFlame, ProfileFlame } from "./profileFlame";
import { fmtValue } from "./profileView";

const answer: Answer = {
  capture: "tail-profiles",
  sample_type: "cpu/nanoseconds",
  sample_types: ["cpu/nanoseconds", "alloc_space/bytes"],
  profiles: 3,
  frames: [
    { name: "total", depth: 0, self: 0, total: 40_000_000 },
    { name: "main", depth: 1, self: 0, total: 40_000_000 },
    { name: "parseJSON", depth: 2, self: 30_000_000, total: 30_000_000 },
    { name: "runtime.mallocgc", depth: 2, self: 10_000_000, total: 10_000_000 },
  ],
};

function stub(a: Answer): string[] {
  const urls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) => {
      urls.push(url);
      return Promise.resolve(new Response(JSON.stringify(a)));
    }),
  );
  return urls;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

const table = (): HTMLElement => screen.getByRole("table");

describe("ProfileFlame", () => {
  it("starts with the newest capture on Main, which has no live tail", async () => {
    setMain(true);
    const urls: string[] = [];
    vi.stubGlobal("fetch", (url: string) => {
      urls.push(url);
      const caps = { captures: [{ id: "old" }, { id: "new" }] };
      return Promise.resolve(
        new Response(JSON.stringify(url.includes("/captures") ? caps : answer)),
      );
    });
    render(<ProfileFlame live={false} />);
    await vi.waitFor(() => {
      expect(urls.some((u) => u.includes("capture=new"))).toBe(true);
    });
    expect(urls.some((u) => u.includes("tail-profiles"))).toBe(false);
    setMain(false);
  });

  it("shows the table and the flame graph and changes the sample type", async () => {
    const urls = stub(answer);
    render(<ProfileFlame live={false} />);
    await screen.findByText(/3 profiles/);
    expect(within(table()).getByText("parseJSON")).toBeTruthy();
    expect(within(table()).queryByText("Self %")).toBeNull();
    fireEvent.click(screen.getByText("Top table"));
    expect(within(table()).getAllByText("100.0%").length).toBe(1);
    fireEvent.click(screen.getByText("Both"));
    expect(screen.getByLabelText(/^parseJSON · total 30.0 ms \(75.0%\)/)).toBeTruthy();
    fireEvent.click(screen.getByText("alloc_space/bytes"));
    await vi.waitFor(() => {
      expect(urls.some((u) => u.includes("sample_type=alloc_space%2Fbytes"))).toBe(true);
    });
  });

  it("searches, picks a function, zooms and shows the sandwich", async () => {
    stub(answer);
    render(<ProfileFlame live={false} />);
    await screen.findByText(/3 profiles/);
    const bar = (name: string): HTMLElement => screen.getByLabelText(new RegExp("^" + name + " ·"));
    fireEvent.input(screen.getByPlaceholderText("Search functions…"), {
      target: { value: "json" },
    });
    expect(bar("runtime.mallocgc").classList.contains("dim")).toBe(true);
    expect(within(table()).queryByText("main")).toBeNull();
    fireEvent.input(screen.getByPlaceholderText("Search functions…"), { target: { value: "" } });

    // A click on a frame zooms on it and chooses its function.
    fireEvent.click(bar("parseJSON"));
    expect(bar("parseJSON").style.width).toBe("100%");
    expect(bar("main").classList.contains("dim")).toBe(true);
    expect(bar("parseJSON").classList.contains("dim")).toBe(false);
    expect(screen.queryByLabelText(/^runtime.mallocgc ·/)).toBeNull();
    // The hint names the zoomed frame and how to zoom out.
    expect(screen.getByText(/^Zoomed on parseJSON\. Click it again or Reset zoom/)).toBeTruthy();
    fireEvent.click(screen.getByText("Reset zoom"));
    expect(bar("runtime.mallocgc")).toBeTruthy();
    expect(screen.getByText("Click a frame to zoom on it.")).toBeTruthy();

    fireEvent.click(screen.getByText("Sandwich"));
    expect(screen.getByText("Callers of parseJSON")).toBeTruthy();
    fireEvent.click(screen.getByText("Clear parseJSON"));
    // With no chosen function, the sandwich shows the top function.
    expect(screen.getByText(/Callers of parseJSON \(the top function/)).toBeTruthy();
    fireEvent.click(screen.getByText("Top table"));
    fireEvent.click(within(table()).getByText("main"));
    expect(screen.getByText("Clear main")).toBeTruthy();
    fireEvent.click(screen.getByText("Flame graph"));
    fireEvent.mouseEnter(bar("main"));
    expect(screen.getAllByText(/^main · total 40.0 ms/).length).toBe(1);
    fireEvent.mouseLeave(bar("main"));
    // The keyboard focus shows the frame too.
    fireEvent.focus(bar("parseJSON"));
    expect(screen.getAllByText(/^parseJSON · total 30.0 ms/).length).toBe(1);
  });

  it("says when there are no profiles", async () => {
    stub({
      ...answer,
      sample_types: [],
      frames: [{ name: "total", depth: 0, self: 0, total: 0 }],
      profiles: 0,
    });
    render(<ProfileFlame live={false} />);
    await screen.findByText("No profiles yet.");
  });
});

describe("flame graph in the detail panel", () => {
  it("shows the flame graph of one item", async () => {
    const urls = stub(answer);
    const r = {
      seq: 7,
      signal: "profiles",
      name: "cpu/nanoseconds",
      item: {},
      resource: {},
      scope: {},
    } as unknown as CapturedItem;
    render(
      <ItemDetail
        r={r}
        capture={{ id: "tail-profiles" } as CaptureInfo}
        onTrace={() => undefined}
      />,
    );
    fireEvent.click(screen.getByText("Flame graph"));
    await screen.findByLabelText(/^parseJSON ·/);
    expect(urls).toContain("/api/v1" + flameURL("", "tail-profiles", 7));
  });

  it("keeps a gap above an error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(new Response(JSON.stringify({ error: "not recorded" }), { status: 404 })),
      ),
    );
    render(<ItemFlame capture="tail-profiles" seq={7} />);
    const banner = await screen.findByText(/not recorded/);
    expect(banner.closest(".mt-3")).toBeTruthy();
  });
});

describe("fmtValue", () => {
  it("writes a value in its unit", () => {
    expect(fmtValue(2_500_000_000, "cpu/nanoseconds")).toBe("2.50 s");
    expect(fmtValue(5, "samples/count")).toBe("5");
    expect(fmtValue(2048, "alloc_space/bytes")).toMatch(/KiB|KB/);
  });
});
