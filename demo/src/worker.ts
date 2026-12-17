// The demo Worker (docs/demo.md). It serves the UI of a release as static
// assets with the demo bar, and the recorded API answers with their times
// moved to now. It has no backend.

import { BANNER_HTML, BANNER_LINK } from "./banner";
import { handle } from "./handler";

interface Env {
  ASSETS: Fetcher;
}

function addBanner(response: Response): Response {
  return new HTMLRewriter()
    .on("head", {
      element: (e) => {
        e.append(BANNER_LINK, { html: true });
      },
    })
    .on("body", {
      element: (e) => {
        e.prepend(BANNER_HTML, { html: true });
      },
    })
    .transform(response);
}

export default {
  fetch(request: Request, env: Env): Promise<Response> {
    const origin = new URL(request.url).origin;
    return handle(request, {
      asset: (path) => env.ASSETS.fetch(new Request(origin + path)),
      addBanner,
      now: () => Date.now(),
    });
  },
} satisfies ExportedHandler<Env>;
