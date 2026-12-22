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

// A long SQL text, for the backend-limits check.
const QUERY =
  "SELECT o.id, o.status, o.total, o.currency, o.created_at, c.id, c.tier, c.country, i.sku, i.quantity, i.price " +
  "FROM orders o JOIN customers c ON c.id = o.customer_id JOIN order_items i ON i.order_id = o.id " +
  "WHERE o.created_at > now() - interval '1 day' AND o.status IN ('new', 'paid', 'shipped') ORDER BY o.created_at DESC";

function resource(service: string, version: string) {
  return {
    attributes: [
      str("service.name", service),
      str("service.version", version),
      str("k8s.namespace.name", "shop"),
      str("k8s.pod.name", `${service}-7d9f8b6c5-x2x7q`),
    ],
  };
}

interface SpanArgs {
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
    traceId: TRACE,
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

function scopeSpans(service: string, version: string, spans: object[]) {
  return {
    resource: resource(service, version),
    scopeSpans: [{ scope: { name: "io.opentelemetry.http", version: "1.31.0" }, spans }],
  };
}

const traces = {
  resourceSpans: [
    scopeSpans("frontend", "2.4.1", [
      span({
        id: "eee19b7ec3c1b174",
        name: "POST /api/checkout",
        kind: 2,
        start: 0,
        end: 182,
        attrs: [
          str("http.request.method", "POST"),
          str("http.route", "/api/checkout"),
          int("http.response.status_code", 200),
        ],
      }),
      span({
        id: "eee19b7ec3c1b175",
        name: "GET /healthz",
        kind: 2,
        start: 3,
        end: 4,
        attrs: [str("http.request.method", "GET"), str("url.path", "/healthz"), int("http.response.status_code", 200)],
      }),
    ]),
    scopeSpans("checkout", "1.9.0", [
      span({
        id: "aaa19b7ec3c1b100",
        parent: "eee19b7ec3c1b174",
        name: "PlaceOrder",
        kind: 2,
        start: 5,
        end: 170,
        attrs: [str("rpc.system", "grpc"), str("rpc.service", "CheckoutService"), str("app.user.tier", "gold")],
      }),
      span({
        id: "aaa19b7ec3c1b101",
        parent: "aaa19b7ec3c1b100",
        name: "SELECT orders",
        kind: 3,
        start: 10,
        end: 42,
        attrs: [
          str("db.system.name", "postgresql"),
          str("db.operation.name", "SELECT"),
          str("db.collection.name", "orders"),
          // Longer than max_attribute_value_length of demo/config.yaml (Insights > Checks).
          str("db.query.text", QUERY),
        ],
      }),
    ]),
    scopeSpans("payment", "0.12.3", [
      span({
        id: "bbb19b7ec3c1b200",
        parent: "aaa19b7ec3c1b100",
        name: "Charge",
        kind: 2,
        start: 50,
        end: 160,
        attrs: [
          str("rpc.system", "grpc"),
          str("rpc.service", "PaymentService"),
          str("app.payment.provider", "demo-pay"),
        ],
      }),
      span({
        id: "bbb19b7ec3c1b201",
        parent: "bbb19b7ec3c1b200",
        name: "POST /v1/charges",
        kind: 3,
        start: 60,
        end: 150,
        attrs: [
          str("http.request.method", "POST"),
          str("server.address", "pay.example.invalid"),
          int("http.response.status_code", 502),
          // An old semantic-convention name (Insights > Checks) and a
          // made-up e-mail address (Insights > PII).
          str("http.method", "POST"),
          str("app.customer.email", "jane.doe@example.com"),
        ],
        error: "upstream returned 502",
      }),
    ]),
  ],
};

// log is one log record. A log of a span (spanId) has the trace id of the
// demo trace; a log with no span has no trace id.
function log(service: string, severity: [number, string], body: string, at: number, spanId?: string) {
  return {
    resource: resource(service, "1.0.0"),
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

// The logs of the demo trace: each one in the service and the time of its span.
const traceLogs = {
  resourceLogs: [
    log("frontend", [9, "INFO"], "checkout started", 1, "eee19b7ec3c1b174"),
    log("checkout", [9, "INFO"], '{"msg":"order 4711 saved","order_id":4711}', 40, "aaa19b7ec3c1b101"),
    log("payment", [13, "WARN"], "retrying charge, attempt 2", 100, "bbb19b7ec3c1b201"),
    log(
      "payment",
      [17, "ERROR"],
      "charge failed for card 4111 1111 1111 1111: upstream returned 502",
      150,
      "bbb19b7ec3c1b201",
    ),
  ],
};

// The logs with no trace. They show three detectors of Insights: the same
// log record two times (Duplicates), a log of a batch job more than 5
// minutes late (Clock skew, max_delay of demo/config.yaml) and a made-up
// test card number (PII, in traceLogs).
const logs = {
  resourceLogs: [
    log("frontend", [9, "INFO"], "product cache refreshed: 320 items", 1),
    log("frontend", [9, "INFO"], "product cache refreshed: 320 items", 1),
    log("batch-importer", [9, "INFO"], "nightly import finished: 1200 rows", -400_000),
    log("batch-importer", [17, "ERROR"], "import of feed 'suppliers' failed: timeout after 30 s", -399_000),
  ],
};

function point(value: number, attrs: object[]) {
  return { timeUnixNano: ms(0), asDouble: value, attributes: attrs };
}

const metrics = {
  resourceMetrics: [
    {
      resource: resource("checkout", "1.9.0"),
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
                    startTimeUnixNano: ms(-60_000),
                    timeUnixNano: ms(0),
                    count: "12",
                    sum: 1.9,
                    bucketCounts: ["2", "6", "3", "1", "0"],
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
                    startTimeUnixNano: ms(-60_000),
                    timeUnixNano: ms(0),
                    asInt: "4711",
                    attributes: [str("app.user.tier", "gold")],
                  },
                  {
                    startTimeUnixNano: ms(-60_000),
                    timeUnixNano: ms(0),
                    asInt: "815",
                    attributes: [str("app.user.tier", "free")],
                  },
                ],
              },
            },
            {
              name: "process.memory.usage",
              unit: "By",
              gauge: { dataPoints: [point(48_000_000, [])] },
            },
          ],
        },
      ],
    },
  ],
};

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
  ...FUNCTIONS.slice(1).map((_, i) => ({ lines: [{ functionIndex: i + 1, line: String(10 * (i + 1)) }] })),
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
      resource: resource("checkout", "1.9.0"),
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
      resource: resource("payment", "0.12.3"),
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

// Each signal: its request, its mean rate (requests/s) and the phase of its wave.
const SIGNALS: [LoadSpec["signal"], object, number, number][] = [
  // The waves of traces have new ids and no logs; linked() adds traces with logs.
  ["traces", traces, 3, 0],
  ["logs", logs, 5, 1.6],
  ["metrics", metrics, 4, 3.1],
  ["profiles", profiles, 3, 4.7],
];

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

/** LINKED is the number of traces (each with its logs) that linked() sends at each step. */
export const LINKED = 8;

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

/**
 * linked is LINKED copies of the demo trace and their logs, each copy with
 * its own new ids and a time in the last step before now (Unix ms), so the
 * Trace and Logs tabs of each item show the other signal. The traces and
 * the logs are one request each (rate below 1 / duration).
 */
// LINKED_SPANS is the demo trace with the resource attribute app.flow, so
// that the capture "checkout flow" (demo/config.yaml) keeps these traces
// whole, for as long as the captures keep their logs.
const LINKED_SPANS = traces.resourceSpans.map((rs) => ({
  ...rs,
  resource: { attributes: [...rs.resource.attributes, str("app.flow", "checkout")] },
}));

export function linked(now: number): LoadSpec[] {
  const spans: string[] = [];
  const logs: string[] = [];
  for (let c = 0; c < LINKED; c++) {
    const ids = new Map<string, string>();
    const at = now - Math.round(((LINKED - 1 - c) * WAVE_STEP_S * 1000) / LINKED);
    const base = BigInt(at) * 1_000_000n - T0;
    spans.push(fresh(LINKED_SPANS, ids, base).slice(1, -1));
    logs.push(fresh(traceLogs.resourceLogs, ids, base).slice(1, -1));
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

/** The runs to start at a step, one per signal. linked() comes at LINKED_AT_S of the step. */
export function waveLoads(step: number): LoadSpec[] {
  return SIGNALS.map(([signal, body, mean, phase]) => load(signal, body, waveRate(mean, phase, step)));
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
  return Array.from({ length: n }, (_, i) => {
    const at = Math.round((i * spec.duration_s * 1000) / n);
    // The demo trace takes 182 ms: it ends at the time of the request.
    const base = BigInt(start + at - 182) * 1_000_000n - T0;
    const body = spec.edits.shift_to_now ? fresh(JSON.parse(spec.otlp) as object, new Map(), base) : spec.otlp;
    return { path: OTLP_PATHS[spec.signal], body, at };
  });
}

/** The runs of the first step (for the tests and the docs). */
export const SEED_LOADS: LoadSpec[] = waveLoads(0);
