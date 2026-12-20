import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { BANNER_CSS, bannerHTML, isMacAgent } from "../src/banner";

const MAC =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Safari/605.1.15";
const WIN =
  "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/140.0 Safari/537.36";
const LINUX = "Mozilla/5.0 (X11; Linux x86_64) Chrome/140.0 Safari/537.36";

describe("demo bar", () => {
  it("tells if the visitor is on macOS", () => {
    expect(isMacAgent(MAC)).toBe(true);
    expect(
      isMacAgent("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)"),
    ).toBe(true);
    expect(isMacAgent(WIN)).toBe(false);
    expect(isMacAgent(LINUX)).toBe(false);
    expect(isMacAgent("")).toBe(false);
  });

  it("shows only the shortcut of the system of the visitor", () => {
    expect(bannerHTML(MAC)).toContain("Push ⌘K to find a page.");
    expect(bannerHTML(MAC)).not.toContain("Ctrl");
    expect(bannerHTML(WIN)).toContain("Push Ctrl+K to find a page.");
    expect(bannerHTML(WIN)).not.toContain("⌘");
  });

  it("hides the shortcut on touch devices", () => {
    expect(bannerHTML(LINUX)).toContain('<span class="osk-demo-key">');
    expect(BANNER_CSS).toMatch(
      /@media \(hover: none\) and \(pointer: coarse\) \{\s*\.osk-demo-key \{\s*display: none;/,
    );
  });

  it("shows the short text on a phone, so it is not cut", () => {
    expect(bannerHTML(LINUX)).toContain(
      '<span class="osk-demo-more">Changes are not possible here. </span>',
    );
    expect(BANNER_CSS).toMatch(
      /@media \(max-width: 600px\) \{\s*\.osk-demo-more \{\s*display: none;/,
    );
  });

  it("keeps the bar above the open detail on a narrow screen", () => {
    expect(BANNER_CSS).toMatch(
      /@media \(max-width: 1000px\) \{\s*\.detail\.open \{\s*top: 22px;/,
    );
  });

  it("fixes the bar on top and moves the page below it", () => {
    expect(BANNER_CSS).toMatch(/^body \{\s*padding-top: 22px;/);
    expect(BANNER_CSS).toMatch(
      /\.osk-demo-bar \{\s*position: fixed;\s*top: 0;\s*left: 0;\s*right: 0;/,
    );
  });
  it("stays above every layer of the app", () => {
    const css = readFileSync(
      new URL("../../web/src/style.css", import.meta.url).pathname,
      "utf8",
    );
    const app = Math.max(
      ...[...css.matchAll(/z-index:\s*(\d+)/g)].map((m) => Number(m[1])),
    );
    const bar = Number(
      /\.osk-demo-bar \{[^}]*z-index: (\d+);/.exec(BANNER_CSS)?.[1],
    );
    expect(bar).toBeGreaterThan(app);
  });
});
