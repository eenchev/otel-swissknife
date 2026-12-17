// The demo bar on top of each page. The Worker adds it to index.html with
// HTMLRewriter and serves its style sheet, so the app itself is not changed.

export const BANNER_PATH = "/__demo/banner.css";

export const BANNER_HTML =
  '<div class="osk-demo-bar" role="status">Demo: a recording of synthetic data. ' +
  "Changes are not possible here.</div>";

export const BANNER_LINK = `<link rel="stylesheet" href="${BANNER_PATH}">`;

// The bar is 28 px high and stays on top. The top bar of the app moves
// down by the same height.
export const BANNER_CSS = `.osk-demo-bar {
  position: sticky;
  top: 0;
  z-index: 20;
  height: 28px;
  padding: 0 20px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  text-align: center;
  font: 600 13px/28px system-ui, sans-serif;
  color: #1f1300;
  background: #f5b83d;
}
header.top {
  top: 28px;
}
`;
