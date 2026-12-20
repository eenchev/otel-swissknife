// The demo notice: a short message under the demo bar each time the demo
// refuses a change. The app shows its own error at the top of the page,
// which can be out of view, so a click on a switch or a button seems to do
// nothing. The Worker serves this script from its own origin, so the CSP
// of the app (script-src 'self') allows it.

export const NOTICE_PATH = "/__demo/notice.js";

/** REFUSED_HEADER marks the answers of the demo that refuse a change. */
export const REFUSED_HEADER = "X-Demo-Refused";

export const NOTICE_SCRIPT = `<script src="${NOTICE_PATH}" defer></script>`;

// The script does two things. It shows the notice for 5 seconds when the
// demo refuses a change (it wraps fetch, and never changes a request or an
// answer). And it marks the controls that change the proxy at once, such
// as the Response switch and the Settings toggles, as not available: they
// look off from the start, and a click on one shows the notice and does
// nothing, so the control does not flip and flip back. The notice is fixed
// under the demo bar, so the page does not move.
export const NOTICE_JS = `(() => {
  const OFF = "osk-demo-off";
  const TITLE = "Not available in the demo";
  let box;
  let timer;
  function show() {
    if (!box) {
      box = document.createElement("div");
      box.className = "osk-demo-notice";
      box.setAttribute("role", "status");
      const b = document.createElement("b");
      b.textContent = "Not available in the demo. ";
      const t = document.createTextNode("This is a recording, so changes do nothing. ");
      const a = document.createElement("a");
      a.href = "https://github.com/eenchev/otel-swissknife#readme";
      a.textContent = "Run it yourself";
      box.append(b, t, a);
      box.addEventListener("click", (e) => { if (e.target !== a) box.hidden = true; });
      document.body.append(box);
    }
    box.hidden = false;
    clearTimeout(timer);
    timer = setTimeout(() => { box.hidden = true; }, 5000);
  }
  const orig = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const res = await orig(input, init);
    if (res.headers.get("${REFUSED_HEADER}")) {
      show();
    }
    return res;
  };
  // The controls that change the proxy at once.
  function live() {
    const out = [...document.querySelectorAll('.seg[aria-label="Response mode"] button, label.check.group-row')];
    for (const l of document.querySelectorAll("label.check")) {
      if (/autosave/.test(l.textContent || "")) out.push(l);
    }
    return out;
  }
  function mark() {
    for (const el of live()) {
      if (!el.classList.contains(OFF)) {
        el.classList.add(OFF);
        el.title = TITLE;
        el.setAttribute("aria-disabled", "true");
      }
    }
  }
  let queued = false;
  function later() {
    if (!queued) {
      queued = true;
      requestAnimationFrame(() => { queued = false; mark(); });
    }
  }
  function stop(e) {
    if (e.target instanceof Element && e.target.closest("." + OFF)) {
      e.preventDefault();
      e.stopImmediatePropagation();
      if (e.type === "click") show();
    }
  }
  document.addEventListener("click", stop, true);
  document.addEventListener("keydown", (e) => { if (e.key === " " || e.key === "Enter") stop(e); }, true);
  document.addEventListener("DOMContentLoaded", () => {
    mark();
    new MutationObserver(later).observe(document.body, { childList: true, subtree: true });
  });
})();
`;
