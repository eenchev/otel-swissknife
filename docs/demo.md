# Demo

The demo shows the UI of OTEL SwissKnife with synthetic data. Visitors can
open each page and each tab, and select items and traces. The demo cannot
change data and it does not receive data.

There are two demos, on Cloudflare Workers, on the free plan:

| Demo | Shows | Address |
|---|---|---|
| Standalone | One process with the complete app | <https://standalone.otel-swissknife.interesting.services> |
| Distributed | Main of a [distributed setup](roles.md), with two ingestors and two analyzers | <https://distributed.otel-swissknife.interesting.services> |

The old address, <https://otel-swissknife.interesting.services>, sends visitors to the
standalone demo.

Both use the same data, the same recorder and the same Worker code. The
differences are in [The distributed demo](#the-distributed-demo).

## How the demo works

Each demo is a recording of the newest stable release. It has no backend.

```text
  CI (demo.yml)                                   Cloudflare
  ┌──────────────────────────────────────┐        ┌───────────────────────────┐
  │ release binary + demo config         │        │ static assets (free)      │
  │   ▲ synthetic load (demo/src/seed.ts)│ deploy │   UI files, recorded      │
  │   │                                  │ ─────► │   answers, manifest       │
  │ recorder (demo/record/record.ts)     │        │ Worker (demo/src)         │
  │   headless browser, API answers      │        │   page + demo bar, API    │
  └──────────────────────────────────────┘        └───────────────────────────┘
```

1. `demo/start.sh` starts the demo feed (`cmd/demofeed`), and
   the binary from the image of the release with `demo/config.yaml`. The config has two `blackhole` destinations with
   faults, filters, transforms, captures, a Kafka receiver, an
   [OTel Arrow](arrow.md) receiver, an OpAMP
   server, [SQLite storage](storage.md) for the captures, the Weaver registry of `examples/contracts` and an OTLP export
   of the own metrics to the own receiver. The receivers, the Kafka broker and the OpAMP server use
   127.0.0.1 of the CI runner only.
2. The demo feed starts a Kafka broker in its process. It writes made-up
   traces and logs of an `inventory` service to the topics `otlp_spans` and
   `otlp_logs`. The Kafka receiver of the proxy reads them. The feed sends
   data in three more protocols to the receivers of the proxy: Zipkin spans of a `shipping` service,
   Prometheus remote-write metrics of a node, and OTel Arrow batches with
   the spans and logs of a `notification` service. The feed also
   connects five fake OpAMP agents: a healthy gateway, a node agent with a
   failing exporter, an agent on plain HTTP, an SDK and an agent that goes
   offline. For the distributed demo, the feed also has an S3 server that
   keeps its objects in memory. The demos do not show the
   [OpAMP client](opamp-client.md): the configs do not set it, and the
   recorder removes its self-metric group from the **Settings** page.
3. The recorder starts synthetic loads for traces, logs, metrics and profiles
   (`demo/src/seed.ts`). Each 2 seconds, it starts a short run for each
   signal. The rate of the runs follows a wave with bursts, thus the charts
   move. The waves repeat each 60 seconds, the length of the demo loop.
   Each 2 seconds, it also sends the traces and the logs of 8 orders, with
   the same new ids, so the **Trace** and **Logs** tabs of an item show the
   other signal. The payment of one order in eight fails: its trace, its logs
   and its status codes all show this. The order numbers come from the clock,
   so the traces, the logs, the metrics and the Kafka messages show the same
   orders. Each service has one version and one pod in all signals. `demo/config.yaml` has a capture filter for each signal with
   few items each second, so its list always shows the items. The other logs have no trace id. The
   data comes in while the recorder clicks through the UI. Then it waits
   until 5 minutes of data are there, the time range of the live charts. The data has findings for each
   detector of **Insights**: an old semantic-convention name, an attribute
   over the backend limit of `demo/config.yaml`, a metric with the id of each
   order as an attribute (high cardinality), a made-up e-mail address
   and test card number (PII), a log record sent two times (Duplicates) and
   a log of a batch job more than 5 minutes late (Clock skew).
4. The recorder opens the UI in a headless browser (in CI, the Chrome of
   the runner, so there is no browser download). It opens all pages at the
   same time, each in its own tab. On each page it opens each tab, and
   clicks the buttons that only calculate a result (for example Compare
   and Preview). It records the API requests of the UI. It blocks all other
   writes, so the recording does not change the proxy. It clicks these
   buttons on the fresh page and with a choice in each list. It also adds the
   checks of the Collector configs for each Collector release, the checks of the
   example lines of a new filter or transform step, and the
   Composer templates of all signals, thus the **Send a sample** page of each signal
   shows its templates. It sends each template to each destination and through the
   proxy, and tests the connection to each destination. All destinations are
   black holes in the process, so nothing goes out.
5. The recorder gets the answer of each request 30 times, one time each
   2 seconds (a frame). It sends all requests of a frame at the same time.
   It gets the answers of the buttons (`POST`) only in the first frame,
   because they take more time.
   When the app is slow, a frame is longer: the manifest has the start of
   each frame, and the demo plays each frame for its recorded time.
   With the next frame, the recorder gets the details of the new rows of
   the item lists, also of the lists of each capture: the full item (the
   list has short rows), the trace, and the flame graph of a profile. At
   that time the trace is complete, and the item has the answers of its
   destinations. For each item and trace, the recorder also gets the OTLP
   request that **Edit & resend** shows. In the first frame, it gets the
   exports and the bundle of the newest 100 items of each capture, and the
   config files. The recorder also gets the detail of each OpAMP agent in
   each frame. A file has up to 50 details, one per line, because the
   Workers free plan permits 20,000 files.
   A live tail can lose an item before the recorder gets its detail. The
   recorder removes such a row from the lists.
   The recorder does not record the item stream: it never ends. In the
   demo, the stream fails and the UI asks for the rows every 2 s
   ([item feed](item-feed.md)). After the wait, it adds the detail of each metric of the
   **Breakdown** view, also the own metrics of the proxy, which come each
   30 seconds. Before the first frame, it makes sure that the agents are
   connected and that Kafka data comes in. If not, the recording fails.
   It replaces the times in the answers with tokens relative to the
   recording time (`demo/src/snapshot.ts`). Thus a detail always has the
   same times as its row.
6. The recorder saves the UI files of the release, the answers and
   `snap/manifest.json`. The manifest has the request keys, the answer
   files of each key, the start of each frame, and the Content-Security-Policy of the app.
7. CI deploys the Worker and the files with `wrangler deploy`.

### The distributed demo

`demo/start.sh distributed` starts six processes with the configs in
`demo/distributed/`: Main, its [standby](high-availability.md), two ingestors and two analyzers. They share an
S3 bucket (`shared_storage` with `type: s3`), as a real setup does
([roles](roles.md)). The S3 server is a simulation: it is a part of the demo
feed, on 127.0.0.1:9000 of the CI runner. The durable log is a topic on the
Kafka broker of the feed ([Kafka log](kafka-log.md)). The recorder does the same
steps as for the standalone demo, with these differences:

- The recorder sends the synthetic data to the OTLP/HTTP receivers of the
  two ingestors in turn (`OTLP_URLS`), as a load balancer does. Main has no
  receivers, and it runs a load on one ingestor only.
- The two ingestors read the Kafka topics in one consumer group. The feed
  sends the Zipkin and Prometheus data to `ingestor-1`, and the OTel Arrow
  data to `ingestor-2`.
- All processes send their own metrics to an ingestor. Main sends the metrics of
  the pipeline, and the opt-in metric groups are on ([self-metrics](self-metrics.md)).
- The recorder opens Main. It also records the filters of the **Cluster**
  page, and the pipeline, the settings and the stats history of each
  ingestor.
- `demo/start.sh` publishes settings from Main, so the **Settings** tab of
  the **Cluster** page shows [revisions](cluster.md#revisions). `ingestor-2`
  has an override, thus its own revision.
- `status_interval` and `checkpoint_interval` are short, so the data on
  Main changes more often than with the default settings.

The demo uses the UI files of the release without changes. The `demo/`
folder has only the demo parts.

## The Worker

The Worker (`demo/src/handler.ts`) runs only for the page, the API and the
demo bar. Cloudflare serves the other files as static assets, without the
Worker.

| Request | Answer |
|---|---|
| `/`, `/index.html` | The page of the app with the demo bar on top, and the CSP of the app. When the manifest does not load after two tries, the answer is a 503 with a short text, and the browser loads the page again after 3 seconds. The bar shows the palette key of the system of the visitor (⌘K on macOS, Ctrl+K on other systems), from the User-Agent. It does not show the key on touch devices. On a phone it shows a short text, so the text is not cut. The bar is fixed on top of the screen: it does not scroll away, and the page, the top bar of the app and the sidebar start below it. An open detail on a narrow screen starts below the bar, so the bar stays visible. |
| `/__demo/notice.js` | The notice script. The requests that the app sends in the background (`/compose/from-capture`, `/lint/collector`, `/lint/ottl`, `/processors/preview`) show no notice, and the notice hides each red refusal of the app (error boxes, alerts and red error text), so a refusal shows only the yellow notice. Each refused change (403 with the header `X-Demo-Refused`) shows a notice under the demo bar for 5 seconds: "Not available in the demo". Its **✕** closes it. The notice is fixed on the screen, so the page does not move. The controls that change the proxy at once (the **Response** switch, the self-metric and self-telemetry toggles, autosave) look off from the start. A click on one shows the notice and does nothing. |
| `/api/...` that is in the recording | The recorded answer of the frame that plays now. The times move to now, so the data looks live. |
| `GET /api/v1/captures/{id}/items` or `/rows` with a search, a filter or a time window | The recorded list, cut to the items that match. A visitor can type any text, so the recording cannot have all the answers. The list has the newest 200 items. |
| `GET /api/v1/requests/{signal}` | The recorded list of the newest 200 requests, cut to the status and the limit. |
| `POST /api/v1/compose/from-capture` | The recorded OTLP request of the items (up to 30), of the trace, or of the newest 100 items of the capture. Only the Composer page of the visitor gets it. |
| `GET` of an export, a bundle, a config file or `/metrics` | The recorded file. `export?seq=` has the picked items. |
| `POST /api/v1/compose/send` | The recorded answer, when the visitor did not change the template. A changed request gets a 403. |
| `GET` that is not in the recording | 404. |
| `POST`, `PUT` or `DELETE` that is not in the recording | 403, with the message that the demo cannot do this. The UI shows this message, for example under the rate chart after **Reset**. |
| `/auth/me` | 204, as the app with sign-in off. |
| A body over 64 KiB | 413. |
| Other methods | 405. |

The frames of each request play in a loop, so the counters and the lists
change.

## Security

- The demo has no backend, no storage and no secrets. A visitor can only
  get the recorded files.
- The data is synthetic. The demo does not receive data.
- The Kafka broker, the S3 server and the OpAMP agents are dummies. They run only in CI,
  during the recording, on 127.0.0.1 of the runner. The deployed demo has
  no broker, no S3 server and no OpAMP server. It has only the recorded answers. Thus the
  **Restart** and **Apply** buttons of the agents get a 403, as all
  other writes.
- All answers have a strict Content-Security-Policy, HSTS,
  `X-Frame-Options: DENY`, `nosniff`, `no-referrer` and the
  cross-origin isolation headers. The static assets get the same headers
  from `_headers`.
- The page gets the CSP of the app: scripts only from the same origin and
  the hash of the inline script.
- The Worker removes `Set-Cookie`. The API answers have
  `Cache-Control: no-store`.
- The demo cannot make a bill. On the Workers free plan, Cloudflare does
  not charge for more requests: the requests above the limit of 100,000
  Worker requests each day fail until 00:00 UTC. The static files are free
  and have no limit. The Worker uses no KV, Durable Objects, D1, R2 or
  other paid product. Keep the account on the free plan, or set a spending
  limit when you change to Workers Paid.
- The two demos are two Workers in one account. They share the daily limit
  of the free plan.
- Each client (its IP address) can send 600 Worker requests each minute to
  each demo, in each Cloudflare location. More requests get `429 Too Many Requests`
  with `Retry-After: 60`. The `LIMIT` rate limit binding of
  `wrangler.jsonc` counts them; it has no cost. One open page sends less
  than half of the limit. The Worker still runs for a refused request, thus
  the limit stops one client from using the Worker for many visitors, but
  it does not keep the daily requests for the others. To refuse a client
  before the Worker runs, add a rate limit rule in the Cloudflare dashboard
  (Security, WAF, Rate limiting rules).

## Deploy

### One-time setup

1. In the Cloudflare dashboard, create an API token from the template
   **Edit Cloudflare Workers**. Set **Account resources** to your account
   and **Zone resources** to the zone of the demo domain.
2. Add the token and the account ID as secrets of the GitHub repository:

   ```bash
   gh secret set CLOUDFLARE_API_TOKEN
   gh secret set CLOUDFLARE_ACCOUNT_ID
   ```

The Worker names, the domains and the routes are in `demo/wrangler.jsonc`.
The distributed demo is its environment `distributed`
(`wrangler deploy --env distributed`). Both domains are in one zone, so one
token is sufficient.
The first deploy makes the DNS record and the certificate of the custom
domain. Each deploy sets the custom domains of the Worker to the list in
`demo/wrangler.jsonc`. Thus, when you change the domain, the next deploy
also removes the old custom domain and its DNS record. The API token must
have the zone of the new domain in its **Zone resources**.

### Deploy the newest release

Push a tag `demo-*`, or start the `demo` workflow by hand:

```bash
git tag demo-2026-12-17 && git push origin demo-2026-12-17
```

The workflow has one job for each demo. Each job records the newest stable
release (`vMAJOR.MINOR.PATCH`, not a pre-release) and deploys it. When one
job fails, the other demo still gets its deploy. A deploy makes a new version of the
Worker. Cloudflare moves all traffic to the new version at one time, so
there is no downtime. A page that was open before the deploy can get one
answer from the new version.

A pull request that changes `demo/` builds the app from its own source,
records a short version of the two demos, checks them and builds the
Workers. It does not deploy. A deploy uses the last release: when the demo
configs have a key that is not in a release yet, deploy after the release.

## Run the demo on your computer

`demo/start.sh` starts one of the two demos and its demo feed, and
prints the folder with the logs. The processes run until you stop them.
Stop all of them before you start a demo again.

```bash
make build
go build -o bin/demofeed ./cmd/demofeed
demo/start.sh standalone bin/otel-swissknife bin/demofeed   # or: distributed
cd demo && npm ci && npx playwright install chromium
# Only for the distributed demo: the receivers of the two ingestors.
# export OTLP_URLS=http://127.0.0.1:14321,http://127.0.0.1:14322
OSK_URL=http://127.0.0.1:8080 WARMUP_S=20 FRAMES=5 npm run record
npx wrangler dev
```

Then open <http://localhost:8787>.

## Change the demo

- Data: `demo/src/seed.ts` (the synthetic loads), `cmd/demofeed` (the
  Kafka messages, the Zipkin, Prometheus and OTel Arrow data, the S3 server and the OpAMP agents) and the configs
  `demo/config.yaml` and `demo/distributed/` (destinations, faults, filters,
  captures, receivers). Keep the two demos the same where the role permits it.
- The demo bar: `demo/src/banner.ts`.
- The answers that the Worker makes from the recording: `demo/src/queries.ts`.
- What the recorder clicks: `ACTIONS` and `COMPUTE` in
  `demo/record/record.ts`. Add a button to `ACTIONS` only when it does
  not change the proxy. Add a write to `COMPUTE` only when it only
  calculates a result.

Run the tests with `npm test` in `demo/` (coverage at least 80%).

## Check a recording

`npm run check` (demo/record/check.ts) serves the recording in `OUT` with the Worker handler on 127.0.0.1:8788. It opens every page, tab, Insights lens and Pipeline stage (and the Health page, or the Cluster page of the distributed demo), the item list of each capture, and the first and the last item or agent of each list. It opens each route one time, and 6 browser pages do the routes at the same time (`CHECK_WORKERS` changes the number). It fails when a page shows the demo notice or a red error box without a click, or asks for an answer that is not in the recording. Then it uses the pages as a visitor does: it searches in the item lists, opens an item in the Composer with **Edit & resend**, downloads the capture and the config, loads older requests, and sends a template. Then on each route it clicks each button that changes something (Apply, Save, Add, Edit, Reset, Test and others), each on a fresh page. It fails when a click does nothing (no notice and no new element on the page), or when a refusal shows a red error with the refusal text next to the notice. `CHECK_CLICKS=0` skips the clicks. The demo workflow runs it after each recording.
