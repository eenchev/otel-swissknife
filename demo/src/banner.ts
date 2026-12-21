// The demo bar on top of each page. The Worker adds it to index.html with
// HTMLRewriter and serves its style sheet, so the app itself is not changed.

export const BANNER_PATH = "/__demo/banner.css";

/** isMacAgent tells if a User-Agent is of macOS (or iOS, where the hint is hidden). */
export function isMacAgent(userAgent: string): boolean {
  return /Macintosh|Mac OS X|iPhone|iPad/.test(userAgent);
}

/**
 * bannerHTML is the demo bar for the system of the visitor: ⌘K on macOS,
 * Ctrl+K on the other systems. The style sheet hides the key hint on touch
 * devices, which have no keyboard.
 */
export function bannerHTML(userAgent: string): string {
  const key = isMacAgent(userAgent) ? "⌘K" : "Ctrl+K";
  return (
    '<div class="osk-demo-bar" role="status"><span class="osk-demo-text"><b>DEMO</b> ' +
    "Shows a recording of synthetic data. " +
    '<span class="osk-demo-more">Changes are not possible here. </span>' +
    `<span class="osk-demo-key">Push ${key} to find a page. </span>` +
    '<b class="osk-demo-more">DEMO</b></span></div>'
  );
}

export const BANNER_LINK = `<link rel="stylesheet" href="${BANNER_PATH}">`;

// The bar is 22 px high and fixed on top of the screen, so it never
// scrolls away. Its z-index is above all layers of the app (the highest is
// the command palette, 100), so nothing covers it. The page, the top bar of the app and
// the sidebar move down by the same height.
// The bar is a soft orange, with faint stripes at both ends and plain
// orange behind the text.
const STRIPES = "repeating-linear-gradient(-45deg, #e8b25a 0 6px, #f2c57a 6px 12px)";

export const BANNER_CSS = `body {
  padding-top: 22px;
  --bar-h: 22px;
}
.osk-demo-bar {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  z-index: 1000;
  height: 22px;
  display: flex;
  align-items: center;
  gap: 16px;
  overflow: hidden;
  white-space: nowrap;
  font: 500 12px/22px system-ui, sans-serif;
  color: #4a3206;
  background: #f2c57a;
}
.osk-demo-bar::before,
.osk-demo-bar::after {
  content: "";
  flex: 1 1 0;
  min-width: 24px;
  align-self: stretch;
  background: ${STRIPES};
}
.osk-demo-text {
  flex: none;
  max-width: calc(100% - 96px);
  overflow: hidden;
  text-overflow: ellipsis;
}
.osk-demo-text b {
  font-weight: 700;
  letter-spacing: 0.06em;
}
/* A phone shows the short text, so it is not cut. */
@media (max-width: 600px) {
  .osk-demo-more {
    display: none;
  }
}
@media (hover: none) and (pointer: coarse) {
  .osk-demo-key {
    display: none;
  }
}
header.top {
  top: 22px;
}
/* A phone has a top bar that scrolls away with the page. */
@media (max-width: 760px) {
  header.top {
    top: 0;
  }
}
/* A wide screen has the sidebar under the top bar of the app (52 px). A
   narrow one has it in the frame under the top bar. */
.sidebar {
  top: 74px;
}
@media (max-width: 900px) {
  .sidebar {
    top: 0;
  }
}
/* The notice of a refused change (notice.ts), under the bar, in view
   wherever the page is scrolled. */
.osk-demo-notice {
  position: fixed;
  top: 30px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 1000;
  max-width: calc(100vw - 24px);
  box-sizing: border-box;
  padding: 8px 14px;
  border-radius: 6px;
  font: 500 13px/18px system-ui, sans-serif;
  color: #4a3206;
  background: #f2c57a;
  box-shadow: 0 6px 20px rgb(0 0 0 / 35%);
}
.osk-demo-notice[hidden] {
  display: none;
}
.osk-demo-notice a {
  color: inherit;
  text-decoration: underline;
}
/* The ✕ of the notice closes it. */
.osk-demo-close {
  margin-left: 10px;
  padding: 0 4px;
  border: 0;
  border-radius: 4px;
  background: none;
  color: inherit;
  font: inherit;
  cursor: pointer;
  opacity: 0.7;
}
.osk-demo-close:hover {
  opacity: 1;
  background: rgb(0 0 0 / 10%);
}
/* The error box of the app for a refusal: the notice shows it instead. */
.osk-demo-hidden {
  display: none !important;
}
/* A control that is not available in the demo (notice.ts). */
.osk-demo-off {
  opacity: 0.5;
  cursor: not-allowed;
}
.osk-demo-off * {
  cursor: not-allowed;
}
/* On a narrow screen the open detail covers the page, but not the bar. */
@media (max-width: 1000px) {
  .detail.open {
    top: 22px;
  }
}
`;
