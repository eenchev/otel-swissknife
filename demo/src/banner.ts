// The demo bar on top of each page. The Worker adds it to index.html with
// HTMLRewriter and serves its style sheet, so the app itself is not changed.

export const BANNER_PATH = "/__demo/banner.css";

export const BANNER_HTML =
  '<div class="osk-demo-bar" role="status"><span class="osk-demo-text"><b>DEMO</b> ' +
  "Shows a recording of synthetic data. Changes are not possible here. " +
  "Push ⌘K or Ctrl+K to find a page. <b>DEMO</b></span></div>";

export const BANNER_LINK = `<link rel="stylesheet" href="${BANNER_PATH}">`;

// The bar is 22 px high and stays on top. The top bar of the app moves
// down by the same height.
// The bar is a soft orange, with faint stripes at both ends and plain
// orange behind the text.
const STRIPES = "repeating-linear-gradient(-45deg, #e8b25a 0 6px, #f2c57a 6px 12px)";

export const BANNER_CSS = `.osk-demo-bar {
  position: sticky;
  top: 0;
  z-index: 60;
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
header.top {
  top: 22px;
}
.sidebar {
  top: 22px;
  height: calc(100vh - 22px);
}
`;
