// The demo Worker (docs/demo.md). It serves the UI of a release as static
// assets with the demo bar, and the recorded API answers with their times
// moved to now. It has no backend.

import { BANNER_LINK, bannerHTML } from "./banner";
import { handle } from "./handler";
import { NOTICE_SCRIPT } from "./notice";

interface Env {
  ASSETS: Fetcher;
  // The rate limit per client (wrangler.jsonc). It has no cost.
  LIMIT: RateLimit;
}

function addBanner(response: Response, userAgent: string): Response {
  return new HTMLRewriter()
    .on("head", {
      element: (e) => {
        e.append(BANNER_LINK + NOTICE_SCRIPT, { html: true });
      },
    })
    .on("body", {
      element: (e) => {
        e.prepend(bannerHTML(userAgent), { html: true });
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
      allow: async (client) => (await env.LIMIT.limit({ key: client })).success,
    });
  },
} satisfies ExportedHandler<Env>;
