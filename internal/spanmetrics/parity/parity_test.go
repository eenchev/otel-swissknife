package parity

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/connector/connectortest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"

	smc "github.com/open-telemetry/opentelemetry-collector-contrib/connector/spanmetricsconnector"

	"github.com/eenchev/otel-swissknife/internal/spanmetrics"
)

// point is one metric data point, by metric name and dimensions. Points
// is the number of data points with these dimensions: one per resource
// key.
type point struct {
	Points    int
	Count     uint64
	Sum       float64
	Buckets   string
	Exemplars int
}

type points map[string]*point

func (p points) add(metric, dims string, fn func(*point)) {
	k := metric + " {" + dims + "}"
	if p[k] == nil {
		p[k] = &point{}
	}
	fn(p[k])
}

// --- the test data ---

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

type spanSpec struct {
	trace, id, parent byte
	name              string
	kind              ptrace.SpanKind
	code              ptrace.StatusCode
	start, end        time.Duration
	attrs             map[string]any
	events            []map[string]any // each has "name" and its attributes
}

func addSpans(rs ptrace.ResourceSpans, scope string, specs ...spanSpec) ptrace.ScopeSpans {
	ss := rs.ScopeSpans().AppendEmpty()
	ss.Scope().SetName(scope)
	for _, s := range specs {
		sp := ss.Spans().AppendEmpty()
		sp.SetTraceID(pcommon.TraceID{s.trace, 1})
		sp.SetSpanID(pcommon.SpanID{s.trace, s.id, 1})
		if s.parent != 0 {
			sp.SetParentSpanID(pcommon.SpanID{s.trace, s.parent, 1})
		}
		sp.SetName(s.name)
		sp.SetKind(s.kind)
		sp.Status().SetCode(s.code)
		sp.SetStartTimestamp(pcommon.NewTimestampFromTime(t0.Add(s.start)))
		sp.SetEndTimestamp(pcommon.NewTimestampFromTime(t0.Add(s.end)))
		_ = sp.Attributes().FromRaw(s.attrs)
		for _, e := range s.events {
			ev := sp.Events().AppendEmpty()
			ev.SetName(fmt.Sprint(e["name"]))
			for k, v := range e {
				if k != "name" {
					ev.Attributes().PutStr(k, fmt.Sprint(v))
				}
			}
		}
	}
	return ss
}

func resource(td ptrace.Traces, attrs map[string]any) ptrace.ResourceSpans {
	rs := td.ResourceSpans().AppendEmpty()
	_ = rs.Resource().Attributes().FromRaw(attrs)
	return rs
}

const ms = time.Millisecond

// traces are representative traces: a full trace with children that
// overlap, an error trace with events, a second host, spans without a
// service, a trace that is not complete, a zero and a negative duration,
// and a duration on a bucket bound.
func traces() ptrace.Traces {
	td := ptrace.NewTraces()
	server, client, internal := ptrace.SpanKindServer, ptrace.SpanKindClient, ptrace.SpanKindInternal
	ok, unset, errc := ptrace.StatusCodeOk, ptrace.StatusCodeUnset, ptrace.StatusCodeError
	get := map[string]any{"http.route": "/cart", "http.request.method": "GET", "http.response.status_code": 200}
	a := resource(td, map[string]any{
		"service.name": "checkout", "host.name": "a", "deployment.environment.name": "prod",
		"k8s.pod.name": "p1", "k8s.namespace.name": "shop",
	})
	addSpans(a, "web",
		spanSpec{
			1, 1, 0, "GET /cart", server, unset, 0, 300 * ms, get,
			[]map[string]any{{"name": "cache miss", "cache.key": "cart"}},
		},
		spanSpec{1, 2, 1, "SELECT", client, ok, 50 * ms, 150 * ms, map[string]any{"db.system.name": "postgresql"}, nil},
		spanSpec{1, 3, 1, "render", internal, unset, 100 * ms, 250 * ms, map[string]any{"k8s.pod.name": "span-pod"}, nil},
		spanSpec{1, 4, 3, "template", internal, unset, 200 * ms, 400 * ms, nil, nil},
		spanSpec{2, 1, 0, "GET /cart", server, errc, 0, 3 * time.Second, get, []map[string]any{
			{"name": "exception", "exception.type": "IOError", "host.name": "event-host"},
			{"name": "exception", "exception.type": "Timeout"},
			{"name": "log"},
		}},
		spanSpec{2, 2, 1, "SELECT", client, errc, 10 * ms, 100 * ms, map[string]any{"db.system.name": "postgresql"}, nil},
		spanSpec{3, 1, 0, "GET /cart", server, unset, 0, 100 * ms, get, nil},
		spanSpec{3, 2, 9, "orphan", internal, unset, 10 * ms, 20 * ms, nil, nil},
		spanSpec{4, 1, 0, "zero", internal, unset, 5 * ms, 5 * ms, nil, nil},
		spanSpec{4, 2, 1, "backwards", internal, unset, 9 * ms, 4 * ms, nil, nil},
	)
	b := resource(td, map[string]any{"service.name": "checkout", "host.name": "b", "k8s.pod.name": "p2"})
	addSpans(b, "web",
		spanSpec{5, 1, 0, "GET /cart", server, ok, 0, 12 * ms, map[string]any{"http.route": "/cart", "user.vip": true}, nil},
		spanSpec{6, 1, 0, "GET /pay", server, unset, 0, 2 * ms, map[string]any{"http.route": "/pay", "retry": 3}, nil},
	)
	// A second scope with a version and sampled spans: th:8 is 50 %
	// (count 2), th:c is 75 % (count 4), th:0 is 100 % (count 1, but
	// extrapolated). SELECT has the same key as in the scope web.
	db := addSpans(a, "db",
		spanSpec{8, 1, 0, "SELECT", client, ok, 0, 20 * ms, map[string]any{"db.system.name": "postgresql"}, nil},
		spanSpec{8, 2, 1, "INSERT", client, unset, 0, 60 * ms, nil, nil},
		spanSpec{8, 3, 1, "INSERT", client, unset, 0, 7 * ms, nil, nil},
		spanSpec{8, 4, 1, "DELETE", client, errc, 0, 900 * ms, nil, nil},
	)
	db.Scope().SetVersion("1.2.0")
	for i, ts := range []string{"ot=th:8", "ot=th:c;rv:abcdefabcdefab", "vendor=x,ot=th:0", "ot=rv:01"} {
		db.Spans().At(i).TraceState().FromRaw(ts)
	}
	c := resource(td, map[string]any{"host.name": "c"})
	addSpans(c, "web", spanSpec{7, 1, 0, "no service", server, unset, 0, ms, nil, nil})
	return td
}

// --- the connector ---

func runConnector(t *testing.T, cfg *smc.Config, td ptrace.Traces) points {
	t.Helper()
	factory := smc.NewFactory()
	cfg.MetricsFlushInterval = 20 * time.Millisecond
	// Read each export when it comes: the connector reuses its data.
	got := make(chan points, 100)
	sink, err := consumer.NewMetrics(func(_ context.Context, md pmetric.Metrics) error {
		if md.DataPointCount() > 0 {
			got <- fromMetrics(md)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	set := connectortest.NewNopSettings(factory.Type())
	set.Resource.Attributes().PutStr("collector.instance.id", spanmetrics.InstanceID)
	conn, err := factory.CreateTracesToMetrics(context.Background(), set, cfg, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Start(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := conn.ConsumeTraces(context.Background(), td); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	// The first export of a new cumulative series has a zero value; the
	// exemplars come only in the first export after a span. Merge the
	// exports of 200 ms: the highest count and the most exemplars.
	out := points{}
	timeout := time.After(5 * time.Second)
	for settle := (<-chan time.Time)(nil); ; {
		select {
		case p := <-got:
			merge(out, p)
			if settle == nil {
				settle = time.After(200 * time.Millisecond)
			}
		case <-settle:
			return out
		case <-timeout:
			t.Fatal("the connector exported nothing")
			return nil
		}
	}
}

func merge(out, p points) {
	for k, v := range p {
		o := out[k]
		if o == nil {
			cp := *v
			out[k] = &cp
			continue
		}
		ex := max(o.Exemplars, v.Exemplars)
		if v.Count > o.Count {
			*o = *v
		}
		o.Exemplars = ex
	}
}

func fromMetrics(md pmetric.Metrics) points {
	out := points{}
	for _, rm := range md.ResourceMetrics().All() {
		for _, sm := range rm.ScopeMetrics().All() {
			for _, m := range sm.Metrics().All() {
				addMetric(out, m)
			}
		}
	}
	return out
}

func addMetric(out points, m pmetric.Metric) {
	switch m.Type() {
	case pmetric.MetricTypeSum:
		for _, dp := range m.Sum().DataPoints().All() {
			out.add(m.Name(), dims(dp.Attributes()), func(p *point) {
				p.Points++
				p.Count += uint64(dp.IntValue())
				p.Exemplars += dp.Exemplars().Len()
			})
		}
	case pmetric.MetricTypeHistogram:
		for _, dp := range m.Histogram().DataPoints().All() {
			out.add(m.Name(), dims(dp.Attributes()), func(p *point) {
				p.Points++
				p.Count += dp.Count()
				p.Sum += dp.Sum()
				p.Buckets = fmt.Sprint(dp.BucketCounts().AsRaw())
				p.Exemplars += dp.Exemplars().Len()
			})
		}
	case pmetric.MetricTypeExponentialHistogram:
		for _, dp := range m.ExponentialHistogram().DataPoints().All() {
			out.add(m.Name(), dims(dp.Attributes()), func(p *point) {
				p.Points++
				p.Count += dp.Count()
				p.Sum += dp.Sum()
				p.Buckets = expText(int(dp.Scale()), dp.ZeroCount(), int(dp.Positive().Offset()), dp.Positive().BucketCounts().AsRaw())
				p.Exemplars += dp.Exemplars().Len()
			})
		}
	default:
		panic("unexpected metric type " + m.Type().String())
	}
}

func dims(attrs pcommon.Map) string {
	var out []string
	for k, v := range attrs.All() {
		out = append(out, k+"="+v.AsString())
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

// expText writes an exponential histogram without the zero buckets at
// the ends.
func expText(scale int, zero uint64, offset int, counts []uint64) string {
	for len(counts) > 0 && counts[0] == 0 {
		counts, offset = counts[1:], offset+1
	}
	for len(counts) > 0 && counts[len(counts)-1] == 0 {
		counts = counts[:len(counts)-1]
	}
	return fmt.Sprintf("scale %d zero %d offset %d %v", scale, zero, offset, counts)
}

// --- the preview ---

func runPreview(t *testing.T, st spanmetrics.Settings, td ptrace.Traces) points {
	t.Helper()
	res, err := spanmetrics.Compute(toSpans(td), st, spanmetrics.MaxLimit)
	if err != nil {
		t.Fatal(err)
	}
	out := points{}
	add := func(tb *spanmetrics.Table, metric string, hist bool) {
		for _, s := range tb.Series {
			var kv []string
			for i, v := range s.Values {
				if v != nil {
					kv = append(kv, tb.Dimensions[i]+"="+*v)
				}
			}
			slices.Sort(kv)
			out.add(metric, strings.Join(kv, ","), func(p *point) {
				p.Points = s.Resources
				p.Count = uint64(s.Calls)
				// The connector keeps exemplars per resource key: compare
				// them only for a series of one resource key.
				p.Exemplars = len(s.Exemplars)
				if s.Resources > 1 {
					p.Exemplars = -1
				}
				if hist {
					p.Sum = s.Sum
					if s.Exponential != nil {
						e := s.Exponential
						p.Buckets = expText(e.Scale, e.ZeroCount, e.Offset, e.Counts)
					} else {
						p.Buckets = fmt.Sprint(s.BucketCounts)
					}
				}
			})
		}
	}
	calls := &spanmetrics.Table{Dimensions: res.Dimensions, Series: res.Series}
	add(calls, res.CallsMetric, false)
	if res.DurationMetric != "" && res.Duration == nil {
		add(calls, res.DurationMetric, true)
	}
	if res.Duration != nil {
		add(res.Duration, res.Duration.Metric, true)
	}
	if res.SelfTime != nil {
		add(res.SelfTime, res.SelfTime.Metric, true)
	}
	if res.Events != nil {
		add(res.Events, res.Events.Metric, false)
	}
	return out
}

// toSpans reads the traces as the proxy reads captured spans.
func toSpans(td ptrace.Traces) []spanmetrics.Span {
	var out []spanmetrics.Span
	for _, rs := range td.ResourceSpans().All() {
		for _, ss := range rs.ScopeSpans().All() {
			for _, sp := range ss.Spans().All() {
				out = append(out, toSpan(rs.Resource().Attributes().AsRaw(), ss.Scope(), sp))
			}
		}
	}
	return out
}

func toSpan(res map[string]any, scope pcommon.InstrumentationScope, sp ptrace.Span) spanmetrics.Span {
	start, end := int64(sp.StartTimestamp()), int64(sp.EndTimestamp())
	var dur float64
	if end > start {
		dur = float64(end-start) / 1e6
	}
	s := spanmetrics.Span{
		Name: sp.Name(), Kind: strings.ToLower(sp.Kind().String()),
		Status: strings.ToUpper(sp.Status().Code().String()), DurationMs: dur,
		Attrs: sp.Attributes().AsRaw(), Resource: res,
		TraceID: sp.TraceID().String(), SpanID: sp.SpanID().String(),
		ParentID: hexOrEmpty(sp.ParentSpanID()), Start: start, End: end,
		ScopeName: scope.Name(), ScopeVersion: scope.Version(), TraceState: sp.TraceState().AsRaw(),
	}
	for _, e := range sp.Events().All() {
		s.Events = append(s.Events, spanmetrics.Event{Name: e.Name(), Attrs: e.Attributes().AsRaw()})
	}
	return s
}

func hexOrEmpty(id pcommon.SpanID) string {
	if id.IsEmpty() {
		return ""
	}
	return id.String()
}

// --- the comparison ---

func compare(t *testing.T, want, got points) {
	t.Helper()
	for k, w := range want {
		g := got[k]
		switch {
		case g == nil:
			t.Errorf("preview has no %s: connector %+v", k, *w)
		case g.Points != w.Points || g.Count != w.Count || g.Buckets != w.Buckets ||
			(g.Exemplars >= 0 && g.Exemplars != w.Exemplars) ||
			math.Abs(g.Sum-w.Sum) > 1e-6:
			t.Errorf("%s:\n  connector %+v\n  preview   %+v", k, *w, *g)
		}
	}
	for k, g := range got {
		if want[k] == nil {
			t.Errorf("connector has no %s: preview %+v", k, *g)
		}
	}
}

func str(s string) *string { return &s }

func TestParity(t *testing.T) {
	cases := []struct {
		name string
		st   spanmetrics.Settings
		cfg  func(*smc.Config)
	}{
		{name: "defaults"},
		{
			name: "dimensions",
			st: spanmetrics.Settings{
				Namespace: "spans",
				Dimensions: []spanmetrics.Dimension{
					{Name: "http.route"},
					{Name: "deployment.environment.name", Default: str("none")},
					{Name: "user.vip"},
					{Name: "retry"},
					{Glob: "k8s.*.name"},
				},
				CallsDimensions:   []spanmetrics.Dimension{{Name: "http.request.method"}},
				ExcludeDimensions: []string{spanmetrics.DimKind},
				Histogram: spanmetrics.Histogram{
					Dimensions: []spanmetrics.Dimension{{Name: "db.system.name"}},
					Unit:       spanmetrics.UnitS, Buckets: []float64{0.01, 0.1, 1},
				},
				ResourceMetricsKeyAttributes: []string{"service.name"},
			},
			cfg: func(c *smc.Config) {
				c.Namespace = "spans"
				c.Dimensions = []smc.Dimension{
					{Name: "http.route"},
					{Name: "deployment.environment.name", Default: str("none")},
					{Name: "user.vip"},
					{Name: "retry"},
					{Glob: "k8s.*.name"},
				}
				c.CallsDimensions = []smc.Dimension{{Name: "http.request.method"}}
				c.ExcludeDimensions = []string{"span.kind"}
				c.Histogram.Dimensions = []smc.Dimension{{Name: "db.system.name"}}
				c.Histogram.Unit = 1 // seconds
				c.Histogram.Explicit = configoptional.Some(smc.ExplicitHistogramConfig{
					Buckets: []time.Duration{10 * ms, 100 * ms, time.Second},
				})
				c.ResourceMetricsKeyAttributes = []string{"service.name"}
			},
		},
		{
			name: "exponential, self time, events and exemplars",
			st: spanmetrics.Settings{
				Histogram: spanmetrics.Histogram{Type: spanmetrics.Exponential, MaxSize: 10, SelfTime: true},
				Events: spanmetrics.Events{Enabled: true, Dimensions: []spanmetrics.Dimension{
					{Name: "exception.type"}, {Glob: "host.*"},
				}},
				Exemplars: spanmetrics.Exemplars{Enabled: true, MaxPerDataPoint: new(2)},
			},
			cfg: func(c *smc.Config) {
				c.Histogram.Exponential = configoptional.Some(smc.ExponentialHistogramConfig{MaxSize: 10})
				c.Histogram.SelfTime = true
				c.Events = smc.EventsConfig{Enabled: true, Dimensions: []smc.Dimension{
					{Name: "exception.type"}, {Glob: "host.*"},
				}}
				c.Exemplars = smc.ExemplarsConfig{Enabled: true, MaxPerDataPoint: 2}
			},
		},
		{
			name: "scope, sampling method, resource attributes",
			st: spanmetrics.Settings{
				IncludeInstrumentationScope: []string{"db", "web"},
				EnableMetricsSamplingMethod: true,
				AddResourceAttributes:       true,
				Histogram:                   spanmetrics.Histogram{Type: spanmetrics.Exponential},
				Exemplars:                   spanmetrics.Exemplars{Enabled: true},
			},
			cfg: func(c *smc.Config) {
				c.IncludeInstrumentationScope = []string{"db", "web"}
				c.EnableMetricsSamplingMethod = true
				c.AddResourceAttributes = true
				c.Histogram.Exponential = configoptional.Some(smc.ExponentialHistogramConfig{MaxSize: 160})
				c.Exemplars = smc.ExemplarsConfig{Enabled: true, MaxPerDataPoint: 5}
			},
		},
		{
			name: "scope only: the first span of a key sets the scope",
			st:   spanmetrics.Settings{IncludeInstrumentationScope: []string{"db", "web"}},
			cfg:  func(c *smc.Config) { c.IncludeInstrumentationScope = []string{"db", "web"} },
		},
		{
			name: "cardinality limit",
			st: spanmetrics.Settings{
				AggregationCardinalityLimit: 3,
				Histogram:                   spanmetrics.Histogram{SelfTime: true},
				Events:                      spanmetrics.Events{Enabled: true, Dimensions: []spanmetrics.Dimension{{Name: "exception.type"}}},
			},
			cfg: func(c *smc.Config) {
				c.AggregationCardinalityLimit = 3
				c.Histogram.SelfTime = true
				c.Events = smc.EventsConfig{Enabled: true, Dimensions: []smc.Dimension{{Name: "exception.type"}}}
			},
		},
		{
			name: "no histogram, no instance id",
			st: spanmetrics.Settings{
				Histogram:         spanmetrics.Histogram{Disable: true},
				ExcludeDimensions: []string{spanmetrics.DimInstance, spanmetrics.DimStatus},
			},
			cfg: func(c *smc.Config) {
				c.Histogram.Disable = true
				c.ExcludeDimensions = []string{"collector.instance.id", "status.code"}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := smc.NewFactory().CreateDefaultConfig().(*smc.Config)
			if tc.cfg != nil {
				tc.cfg(cfg)
			}
			if err := cfg.Validate(); err != nil {
				t.Fatal(err)
			}
			want := runConnector(t, cfg, traces())
			got := runPreview(t, tc.st, traces())
			compare(t, want, got)
		})
	}
}
