// The synthetic load of the demo. The recorder starts a short
// load-generator run per signal every WAVE_STEP_S seconds, through the proxy
// pipeline (route "proxy"), with new ids and timestamps in each request. The
// rate of each run follows a wave with bursts, so the charts move. All
// values are made up.

const T0 = 1_700_000_000_000_000_000n;
const ms = (n: number): string => (T0 + BigInt(n) * 1_000_000n).toString();
const str = (key: string, value: string) => ({ key, value: { stringValue: value } });
const int = (key: string, value: number) => ({ key, value: { intValue: String(value) } });

const TRACE = "5b8efff798038103d269b633813fc60c";
// A health check is a trace of its own.
const HEALTH_TRACE = "0af7651916cd43dd8448eb211c80319c";

/** The time between two orders. */
const ORDER_MS = 250;

/**
 * orderAt is the number of the order at a time (Unix ms). It comes from the
 * clock, so the traces, the logs and the metrics here and the Kafka messages
 * of cmd/demofeed show the same orders.
 */
export const orderAt = (now: number): number => 40_000 + (Math.floor(now / ORDER_MS) % 50_000);

/** paid is false for one order in eight: its payment fails. */
export const paid = (order: number): boolean => order % 8 !== 0;

// pace is the speed of an order: its spans take 0.7 to 1.25 of the usual time.
const pace = (order: number): number => 0.7 + ((order * 7) % 12) * 0.05;

// A long SQL text, for the backend-limits check.
const QUERY =
  "SELECT o.id, o.status, o.total, o.currency, o.created_at, c.id, c.tier, c.country, i.sku, i.quantity, i.price " +
  "FROM orders o JOIN customers c ON c.id = o.customer_id JOIN order_items i ON i.order_id = o.id " +
  "WHERE o.created_at > now() - interval '1 day' AND o.status IN ('new', 'paid', 'shipped') ORDER BY o.created_at DESC";

// The services: each has one version and one pod in all signals. The OpAMP
// agent "checkout" of cmd/demofeed has the same values.
const SERVICES = {
  frontend: { version: "2.4.1", pod: "frontend-5c8b7d6f4-h9k2w" },
  checkout: { version: "1.9.0", pod: "checkout-7d9f8b6c5-x2x7q" },
  payment: { version: "0.12.3", pod: "payment-6f7c9d8b5-t4m8z" },
  "batch-importer": { version: "1.4.0", pod: "batch-importer-29432160-7xk5d" },
};
type Service = keyof typeof SERVICES;

function resource(service: Service) {
  return {
    attributes: [
      str("service.name", service),
      str("service.version", SERVICES[service].version),
      str("k8s.namespace.name", "shop"),
      str("k8s.pod.name", SERVICES[service].pod),
    ],
  };
}

interface SpanArgs {
  trace?: string;
  id: string;
  parent?: string;
  name: string;
  kind: number;
  start: number;
  end: number;
  attrs: object[];
  error?: string;
}

function span(a: SpanArgs) {
  return {
    traceId: a.trace ?? TRACE,
    spanId: a.id,
    ...(a.parent ? { parentSpanId: a.parent } : {}),
    name: a.name,
    kind: a.kind,
    startTimeUnixNano: ms(a.start),
    endTimeUnixNano: ms(a.end),
    attributes: a.attrs,
    status: a.error ? { code: 2, message: a.error } : { code: 1 },
  };
}

function scopeSpans(service: Service, spans: object[]) {
  return {
    resource: resource(service),
    scopeSpans: [{ scope: { name: "io.opentelemetry.http", version: "1.31.0" }, spans }],
  };
}

// orderSpans is the trace of one order. When its payment fails, each span
// on the path of the error has the error.
function orderSpans(order: number) {
  const ok = paid(order);
  const at = (n: number): number => Math.round(n * pace(order));
  const error = (text: string) => (ok ? {} : { error: text });
  return [
    scopeSpans("frontend", [
      span({
        id: "eee19b7ec3c1b174",
        name: "POST /api/checkout",
        kind: 2,
        start: 0,
        end: at(182),
        attrs: [
          str("http.request.method", "POST"),
          str("http.route", "/api/checkout"),
          int("http.response.status_code", ok ? 200 : 502),
        ],
        ...error("checkout failed"),
      }),
    ]),
    scopeSpans("checkout", [
      span({
        id: "aaa19b7ec3c1b100",
        parent: "eee19b7ec3c1b174",
        name: "PlaceOrder",
        kind: 2,
        start: at(5),
        end: at(170),
        attrs: [
          str("rpc.system", "grpc"),
          str("rpc.service", "CheckoutService"),
          str("app.user.tier", order % 4 === 1 ? "free" : "gold"),
        ],
        ...error("payment failed"),
      }),
      span({
        id: "aaa19b7ec3c1b101",
        parent: "aaa19b7ec3c1b100",
        name: "SELECT orders",
        kind: 3,
        start: at(10),
        end: at(42),
        attrs: [
          str("db.system.name", "postgresql"),
          str("db.operation.name", "SELECT"),
          str("db.collection.name", "orders"),
          // Longer than max_attribute_value_length of demo/config.yaml (Insights > Checks).
          str("db.query.text", QUERY),
        ],
      }),
    ]),
    scopeSpans("payment", [
      span({
        id: "bbb19b7ec3c1b200",
        parent: "aaa19b7ec3c1b100",
        name: "Charge",
        kind: 2,
        start: at(50),
        end: at(160),
        attrs: [
          str("rpc.system", "grpc"),
          str("rpc.service", "PaymentService"),
          str("app.payment.provider", "demo-pay"),
        ],
        ...error("payment provider returned 502"),
      }),
      span({
        id: "bbb19b7ec3c1b201",
        parent: "bbb19b7ec3c1b200",
        name: "POST /v1/charges",
        kind: 3,
        start: at(60),
        end: at(150),
        attrs: [
          str("http.request.method", "POST"),
          str("server.address", "pay.example.invalid"),
          int("http.response.status_code", ok ? 200 : 502),
          // An old semantic-convention name (Insights > Checks) and a
          // made-up e-mail address (Insights > PII).
          str("http.method", "POST"),
          str("app.customer.email", "jane.doe@example.com"),
        ],
        ...error("upstream returned 502"),
      }),
    ]),
  ];
}

// The health check, which the filter drop-health-checks of demo/config.yaml drops.
const healthCheck = scopeSpans("frontend", [
  span({
    trace: HEALTH_TRACE,
    id: "eee19b7ec3c1b175",
    name: "GET /healthz",
    kind: 2,
    start: 3,
    end: 4,
    attrs: [str("http.request.method", "GET"), str("url.path", "/healthz"), int("http.response.status_code", 200)],
  }),
]);

// log is one log record. A log of a span (spanId) has the trace id of the
// trace of an order; a log with no span has no trace id.
function log(service: Service, severity: [number, string], body: string, at: number, spanId?: string) {
  return {
    resource: resource(service),
    scopeLogs: [
      {
        scope: { name: "app.logger" },
        logRecords: [
          {
            timeUnixNano: ms(at),
            severityNumber: severity[0],
            severityText: severity[1],
            body: { stringValue: body },
            ...(spanId ? { traceId: TRACE, spanId } : {}),
            attributes: [str("code.function.name", "handle")],
          },
        ],
      },
    ],
  };
}

const INFO: [number, string] = [9, "INFO"];
const WARN: [number, string] = [13, "WARN"];
const ERROR: [number, string] = [17, "ERROR"];

// orderLogs are the logs of the trace of one order: each one in the service
// and the time of its span.
function orderLogs(order: number) {
  const at = (n: number): number => Math.round(n * pace(order));
  const charge = "bbb19b7ec3c1b201";
  const body = JSON.stringify({
    msg: "order saved",
    order_id: order,
    status: paid(order) ? "paid" : "payment_failed",
  });
  return [
    log("frontend", INFO, `checkout of order ${String(order)} started`, 1, "eee19b7ec3c1b174"),
    ...(paid(order)
      ? [log("payment", INFO, `charge accepted for order ${String(order)}`, at(150), charge)]
      : [
          log("payment", WARN, `retrying charge for order ${String(order)}, attempt 2`, at(100), charge),
          log("payment", ERROR, "charge failed for card 4111 1111 1111 1111: upstream returned 502", at(150), charge),
        ]),
    log("checkout", INFO, body, at(165), "aaa19b7ec3c1b100"),
  ];
}

// The logs with no trace. Each fifth step has the logs for three detectors
// of Insights: the same log record two times (Duplicates), logs of a batch
// job more than 5 minutes late (Clock skew, max_delay of demo/config.yaml)
// and, in orderLogs, a made-up test card number (PII).
function otherLogs(step: number) {
  const products = `GET /api/products 200 in ${String(8 + ((step * 5) % 17))} ms`;
  if (step % 5 !== 0) {
    return [log("frontend", INFO, products, 1)];
  }
  const batch = String(1 + ((step / 5) % 40));
  return [
    log("frontend", INFO, "product cache refreshed: 320 items", 1),
    log("frontend", INFO, "product cache refreshed: 320 items", 1),
    log("batch-importer", INFO, `batch ${batch} of feed 'prices' imported: 1200 rows`, -400_000),
    log("batch-importer", ERROR, `batch ${batch} of feed 'suppliers' failed: timeout after 30 s`, -399_000),
  ];
}

function point(value: number, attrs: object[]) {
  return { timeUnixNano: ms(0), asDouble: value, attributes: attrs };
}

// The checkout process started 3 hours ago: its counters have the orders
// since then.
const STARTED = ms(-10_800_000);

function metrics(step: number, now: number) {
  const orders = orderAt(now);
  const share = (n: number, of: number): string => String(Math.floor((orders * n) / of));
  return [
    {
      resource: resource("checkout"),
      scopeMetrics: [
        {
          scope: { name: "app.metrics" },
          metrics: [
            {
              name: "http.server.request.duration",
              unit: "s",
              histogram: {
                aggregationTemporality: 2,
                dataPoints: [
                  {
                    startTimeUnixNano: STARTED,
                    timeUnixNano: ms(0),
                    count: String(orders),
                    sum: orders * 0.12,
                    bucketCounts: [
                      share(1, 6),
                      String(orders - Number(share(1, 6)) - Number(share(1, 4)) - Number(share(1, 12))),
                      share(1, 4),
                      share(1, 12),
                      "0",
                    ],
                    explicitBounds: [0.05, 0.1, 0.25, 0.5],
                    attributes: [str("http.route", "/api/checkout"), str("http.request.method", "POST")],
                  },
                ],
              },
            },
            {
              name: "orders.placed",
              unit: "{order}",
              sum: {
                aggregationTemporality: 2,
                isMonotonic: true,
                dataPoints: [
                  {
                    startTimeUnixNano: STARTED,
                    timeUnixNano: ms(0),
                    asInt: String(orders - Number(share(1, 4))),
                    attributes: [str("app.user.tier", "gold")],
                  },
                  {
                    startTimeUnixNano: STARTED,
                    timeUnixNano: ms(0),
                    asInt: share(1, 4),
                    attributes: [str("app.user.tier", "free")],
                  },
                ],
              },
            },
            {
              // The id of each order makes a new series (Insights > Checks,
              // max_attribute_values of demo/config.yaml).
              name: "payment.amount",
              unit: "{EUR}",
              gauge: {
                dataPoints: Array.from({ length: LINKED }, (_, i) =>
                  point(20 + ((orders - i) % 80), [int("app.order.id", orders - i)]),
                ),
              },
            },
            {
              name: "process.memory.usage",
              unit: "By",
              gauge: { dataPoints: [point(48_000_000 + 4_000_000 * Math.sin(step / 3), [])] },
            },
          ],
        },
      ],
    },
  ];
}

// The shared dictionary of the profiles: index 0 of each table is empty.
const STRINGS = [
  "",
  "cpu",
  "nanoseconds",
  "main",
  "net/http.(*conn).serve",
  "checkout.PlaceOrder",
  "encoding/json.Marshal",
  "database/sql.(*DB).Query",
  "payment.Charge",
  "crypto/tls.(*Conn).Write",
  "runtime.mallocgc",
  "main.go",
  "server.go",
  "order.go",
  "encode.go",
  "sql.go",
  "charge.go",
  "conn.go",
  "malloc.go",
  "thread.name",
];

// fn is a function of STRINGS[name] in the file STRINGS[file].
const fn = (name: number, file: number) => ({ nameStrindex: name, filenameStrindex: file });

// The functions, by index: 1 main, 2 serve, 3 PlaceOrder, 4 Marshal,
// 5 Query, 6 Charge, 7 tls Write, 8 mallocgc.
const FUNCTIONS = [{}, fn(3, 11), fn(4, 12), fn(5, 13), fn(6, 14), fn(7, 15), fn(8, 16), fn(9, 17), fn(10, 18)];

// Location i is line 10*i of function i.
const LOCATIONS = [
  {},
  ...FUNCTIONS.slice(1).map((_, i) => ({
    lines: [{ functionIndex: i + 1, line: String(10 * (i + 1)) }],
  })),
];

// The stacks, leaf first.
const STACKS = [
  {},
  { locationIndices: [3, 2, 1] }, // 1: PlaceOrder
  { locationIndices: [4, 3, 2, 1] }, // 2: Marshal in PlaceOrder
  { locationIndices: [5, 3, 2, 1] }, // 3: Query in PlaceOrder
  { locationIndices: [8, 4, 3, 2, 1] }, // 4: mallocgc in Marshal
  { locationIndices: [6, 2, 1] }, // 5: Charge
  { locationIndices: [7, 6, 2, 1] }, // 6: TLS write in Charge
];

function cpuProfile(id: string, samples: [number, number][]) {
  return {
    profileId: id,
    timeUnixNano: ms(-10_000),
    durationNano: "10000000000",
    sampleType: { typeStrindex: 1, unitStrindex: 2 },
    periodType: { typeStrindex: 1, unitStrindex: 2 },
    period: "10000000",
    attributeIndices: [1],
    samples: samples.map(([stack, ns]) => ({ stackIndex: stack, values: [String(ns)] })),
  };
}

const profiles = {
  resourceProfiles: [
    {
      resource: resource("checkout"),
      scopeProfiles: [
        {
          scope: { name: "go.opentelemetry.io/ebpf-profiler", version: "0.0.1" },
          profiles: [
            cpuProfile("6c6f8b4d0f1e2a3b4c5d6e7f80910a1b", [
              [1, 40_000_000],
              [2, 120_000_000],
              [3, 260_000_000],
              [4, 90_000_000],
            ]),
          ],
        },
      ],
    },
    {
      resource: resource("payment"),
      scopeProfiles: [
        {
          scope: { name: "go.opentelemetry.io/ebpf-profiler", version: "0.0.1" },
          profiles: [
            cpuProfile("7d7f9c5e1a2b3c4d5e6f708192a3b4c5", [
              [5, 70_000_000],
              [6, 210_000_000],
            ]),
          ],
        },
      ],
    },
  ],
  dictionary: {
    stringTable: STRINGS,
    functionTable: FUNCTIONS,
    locationTable: LOCATIONS,
    stackTable: STACKS,
    attributeTable: [{}, { keyStrindex: 19, value: { stringValue: "worker-1" } }],
    mappingTable: [{}],
    linkTable: [{}],
  },
};

export interface LoadSpec {
  signal: "traces" | "metrics" | "logs" | "profiles";
  otlp: string;
  route: "proxy";
  capture: true;
  rate: number;
  duration_s: number;
  workers: number;
  edits: { new_ids: boolean; shift_to_now: boolean };
}

/** The seconds between two runs of a signal. */
export const WAVE_STEP_S = 2;

/** The second of a step when the linked trace and logs go out, after the wave runs stop. */
export const LINKED_AT_S = WAVE_STEP_S - 0.4;

// The waves repeat each LOOP_S seconds: the demo plays its frames in a loop
// of the same length (30 frames of 2 s).
const LOOP_S = 60;

function load(signal: LoadSpec["signal"], body: object, rate: number): LoadSpec {
  return {
    signal,
    otlp: JSON.stringify(body),
    route: "proxy",
    capture: true,
    rate,
    // Shorter than a step: a run stops before the linked runs start
    // (LINKED_AT_S), as the proxy runs at most 4 loads at a time.
    duration_s: WAVE_STEP_S - 0.5,
    workers: 1,
    edits: { new_ids: true, shift_to_now: true },
  };
}

// Each signal: its mean rate (requests/s) and the phase of its wave.
const SIGNALS: [LoadSpec["signal"], number, number][] = [
  // The waves of traces have new ids and no logs; linked() adds traces with logs.
  ["traces", 3, 0],
  ["logs", 5, 1.6],
  ["metrics", 4, 3.1],
  ["profiles", 3, 4.7],
];

/** The request of a signal at a step. Each fifth step, the order of the traces fails. */
function request(signal: LoadSpec["signal"], step: number, now: number): object {
  switch (signal) {
    case "traces":
      return {
        resourceSpans: [...orderSpans(step % 5 === 0 ? 0 : step * 8 + 1 + (step % 7)), healthCheck],
      };
    case "logs":
      return { resourceLogs: otherLogs(step) };
    case "metrics":
      return { resourceMetrics: metrics(step, now) };
    default:
      return profiles;
  }
}

/**
 * The rate at a step: a deep wave of 30 s, a small ripple and a burst every
 * 20 s, each signal at its own phase.
 */
export function waveRate(mean: number, phase: number, step: number): number {
  const t = (step * WAVE_STEP_S) % LOOP_S;
  const turn = (n: number) => (2 * Math.PI * t) / (LOOP_S / n);
  const wave = 1 + 0.75 * Math.sin(turn(2) + phase) + 0.15 * Math.sin(turn(6) + 2 * phase);
  const burst = (step + Math.round(phase * 2)) % 10 === 0 ? 2 : 1;
  return Math.max(0.5, Math.round(mean * wave * burst * 10) / 10);
}

const hex = (n: number): string =>
  Array.from(crypto.getRandomValues(new Uint8Array(n)), (b) => b.toString(16).padStart(2, "0")).join("");

/** LINKED is the number of orders (each a trace with its logs) that linked() sends at each step, and the metric payment.amount shows. */
export const LINKED = (WAVE_STEP_S * 1000) / ORDER_MS;

// fresh gives the ids of a body new values (the same new value for the same
// old one, in all bodies that share ids) and moves its times by base ns.
function fresh(body: object, ids: Map<string, string>, base: bigint): string {
  return JSON.stringify(body)
    .replace(/"(traceId|spanId|parentSpanId|profileId)":"([0-9a-f]+)"/g, (_, k: string, id: string) => {
      if (!ids.has(id)) {
        ids.set(id, hex(id.length / 2));
      }
      return `"${k}":"${ids.get(id) ?? id}"`;
    })
    .replace(/"(\d{19})"/g, (_, t: string) => `"${String(BigInt(t) + base)}"`);
}

// newest is the last time in a body, in ns.
function newest(body: object): bigint {
  const times = [...JSON.stringify(body).matchAll(/"(\d{19})"/g)].map((m) => BigInt(m[1] ?? 0));
  return times.reduce((a, b) => (a > b ? a : b), 0n);
}

// flow is the trace of an order with the resource attribute app.flow, so that
// the capture "checkout flow" (demo/config.yaml) keeps these traces whole, for
// as long as the captures keep their logs.
const flow = (order: number): object[] =>
  orderSpans(order).map((rs) => ({
    ...rs,
    resource: { attributes: [...rs.resource.attributes, str("app.flow", "checkout")] },
  }));

/**
 * linked is the last LINKED orders before now (Unix ms), each with its trace
 * and its logs, new ids and an end in the last step, so the Trace and Logs
 * tabs of each item show the other signal. The traces and the logs are one
 * request each (rate below 1 / duration).
 */
export function linked(now: number): LoadSpec[] {
  const spans: string[] = [];
  const logs: string[] = [];
  for (let c = LINKED - 1; c >= 0; c--) {
    const ids = new Map<string, string>();
    const end = now - c * ORDER_MS;
    const order = orderAt(end);
    const trace = flow(order);
    const base = BigInt(end) * 1_000_000n - newest(trace);
    spans.push(fresh(trace, ids, base).slice(1, -1));
    logs.push(fresh(orderLogs(order), ids, base).slice(1, -1));
  }
  const once = (signal: LoadSpec["signal"], otlp: string): LoadSpec => ({
    ...load(signal, {}, 0.5),
    duration_s: 0.2,
    otlp,
    edits: { new_ids: false, shift_to_now: false },
  });
  return [
    once("traces", `{"resourceSpans":[${spans.join(",")}]}`),
    once("logs", `{"resourceLogs":[${logs.join(",")}]}`),
  ];
}

/**
 * The runs to start at a step and the time now (Unix ms), one per signal.
 * linked() comes at LINKED_AT_S of the step.
 */
export function waveLoads(step: number, now: number): LoadSpec[] {
  return SIGNALS.map(([signal, mean, phase]) => load(signal, request(signal, step, now), waveRate(mean, phase, step)));
}

/** The OTLP/HTTP path of each signal. */
const OTLP_PATHS: Record<LoadSpec["signal"], string> = {
  traces: "/v1/traces",
  metrics: "/v1/metrics",
  logs: "/v1/logs",
  profiles: "/v1development/profiles",
};

export interface OtlpRequest {
  path: string;
  body: string;
  /** When to send it, in ms after the start of the run. */
  at: number;
}

/**
 * otlpRequests is a run as OTLP/HTTP requests, as a client sends them. The
 * distributed demo uses it: its ingestors have no API for a load, and Main
 * runs its loads on one ingestor only. start is the start of the run (Unix ms).
 */
export function otlpRequests(spec: LoadSpec, start: number): OtlpRequest[] {
  const n = Math.max(1, Math.round(spec.rate * spec.duration_s));
  const parsed = JSON.parse(spec.otlp) as object;
  const end = newest(parsed);
  return Array.from({ length: n }, (_, i) => {
    const at = Math.round((i * spec.duration_s * 1000) / n);
    // The newest time of the body is the time of the request.
    const body = spec.edits.shift_to_now ? fresh(parsed, new Map(), BigInt(start + at) * 1_000_000n - end) : spec.otlp;
    return { path: OTLP_PATHS[spec.signal], body, at };
  });
}

/** The runs of the first step (for the tests and the docs). */
export const SEED_LOADS: LoadSpec[] = waveLoads(0, 0);
