// The demo bar on top of each page. The Worker adds it to index.html with
// HTMLRewriter and serves its style sheet, so the app itself is not changed.

export const BANNER_PATH = "/__demo/banner.css";

export const BANNER_HTML =
  '<div class="osk-demo-bar" role="status"><span class="osk-demo-text"><b>DEMO</b> ' +
  "Shows a recording of synthetic data. Changes are not possible here. <b>DEMO</b></span></div>";

export const BANNER_LINK = `<link rel="stylesheet" href="${BANNER_PATH}">`;

// The bar is 28 px high and stays on top. The top bar of the app moves
// down by the same height.
// The bar is orange, with hazard stripes at both ends and plain orange
// behind the text.
const STRIPES = "repeating-linear-gradient(-45deg, #1f1300 0 8px, #f5b83d 8px 16px)";

export const BANNER_CSS = `.osk-demo-bar {
  position: sticky;
  top: 0;
  z-index: 60;
  height: 28px;
  display: flex;
  align-items: center;
  gap: 16px;
  overflow: hidden;
  white-space: nowrap;
  font: 500 13px/28px system-ui, sans-serif;
  color: #1f1300;
  background: #f5b83d;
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
  font-weight: 800;
  letter-spacing: 0.06em;
}
header.top {
  top: 28px;
}
.sidebar {
  top: 28px;
  height: calc(100vh - 28px);
}
`;
