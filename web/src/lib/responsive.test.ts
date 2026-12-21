// The rules that keep the UI usable on phones and tablets (docs/ui-and-api.md,
// Phones and tablets). jsdom has no layout, so the test reads the style sheet.
import css from "../style.css?raw";

// media is the text of every @media block with this condition.
function media(cond: string): string {
  const out: string[] = [];
  let at = css.indexOf(`@media ${cond} {`);
  while (at >= 0) {
    let depth = 0;
    let i = css.indexOf("{", at);
    const start = i;
    for (; i < css.length; i++) {
      depth += css[i] === "{" ? 1 : css[i] === "}" ? -1 : 0;
      if (depth === 0) {
        break;
      }
    }
    out.push(css.slice(start, i));
    at = css.indexOf(`@media ${cond} {`, i);
  }
  return out.join("\n");
}

describe("responsive layout", () => {
  it("collapses the sidebar and wraps the top bar up to 900 px", () => {
    const m = media("(max-width: 900px)");
    expect(m).toMatch(/\.sidebar \{[^}]*transform: translateX\(-100%\)/);
    expect(m).toMatch(/header\.top \{[^}]*flex-wrap: wrap/);
  });
  it("shows the open detail on the full screen when there is one column", () => {
    const m = media("(max-width: 1000px)");
    expect(m).toMatch(/\.split,[^{]*\{[^}]*grid-template-columns: minmax\(0, 1fr\)/);
    expect(m).toMatch(/\.detail\.open \{[^}]*position: fixed;[^}]*inset: 0/);
    expect(m).toMatch(
      /\.detail\.open > \.detail-back \{[^}]*display: flex;[^}]*position: sticky;[^}]*top: 0/,
    );
  });
  it("lets the top bar scroll away on phones", () => {
    const m = media("(max-width: 760px)");
    expect(m).toMatch(/header\.top \{[^}]*position: relative/);
  });
  it("opens the sidebar under the top bar, not over it", () => {
    expect(css).toMatch(/\.frame \{[^}]*position: relative;[^}]*overflow-x: clip/);
    const m = media("(max-width: 900px)");
    expect(m).toMatch(/\.side-folded \.sidebar \{[^}]*position: absolute;[^}]*z-index: 9;/);
    expect(m).toMatch(/\.sidebar-backdrop \{[^}]*position: absolute/);
    // The ☰ keeps its place on all pages, so the brand does not move.
    expect(css).toMatch(/\.menu-btn\.placeholder \{\s*visibility: hidden/);
    expect(m).not.toContain(".menu-btn.placeholder");
  });
  it("keeps each row of tabs on one line that scrolls sideways", () => {
    expect(css).toMatch(/\.page-tabs \{[^}]*overflow-x: auto/);
    expect(css).toMatch(/\.page-tabs a \{[^}]*white-space: nowrap/);
  });
  it("makes touch targets at least 40 px high", () => {
    const m = media("(pointer: coarse)");
    const sel = m.slice(0, m.indexOf("min-height: 40px"));
    for (const s of [
      "button",
      '.listbox [role="option"]',
      "a.btn",
      ".signal-chips a",
      ".sidebar a",
      ".page-tabs a",
    ]) {
      expect(sel).toContain(s);
    }
  });
});
