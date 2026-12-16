package transform

import (
	"context"
	"fmt"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottldatapoint"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottllog"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottlmetric"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottlresource"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottlscope"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottlspan"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottlspanevent"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// OTTL context names.
const (
	ctxResource  = "resource"
	ctxScope     = "scope"
	ctxSpan      = "span"
	ctxSpanEvent = "spanevent"
	ctxMetric    = "metric"
	ctxDataPoint = "datapoint"
	ctxLog       = "log"
)

// Contexts lists the OTTL contexts of each signal; the first is the default.
var Contexts = map[string][]string{
	"traces":  {ctxSpan, ctxSpanEvent, ctxResource, ctxScope},
	"metrics": {ctxDataPoint, ctxMetric, ctxResource, ctxScope},
	"logs":    {ctxLog, ctxResource, ctxScope},
}

func badContext(p config.Processor) error {
	return fmt.Errorf("context %q is not one of %v for %s", p.Context, Contexts[p.Signal], p.Signal)
}

func tracesStep(p config.Processor, c *counters) (func(context.Context, ptrace.Traces), error) {
	switch p.Context {
	case ctxResource:
		g, err := compile(ottlresource.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, td ptrace.Traces) {
			td.ResourceSpans().RemoveIf(func(rs ptrace.ResourceSpans) bool {
				return g.eval(ctx, ottlresource.NewTransformContext(rs.Resource(), rs))
			})
		}, err
	case ctxScope:
		g, err := compile(ottlscope.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, td ptrace.Traces) {
			forResourceSpans(td, func(rs ptrace.ResourceSpans) {
				rs.ScopeSpans().RemoveIf(func(ss ptrace.ScopeSpans) bool {
					return g.eval(ctx, ottlscope.NewTransformContext(ss.Scope(), rs.Resource(), ss, rs))
				})
			})
		}, err
	case ctxSpan:
		g, err := compile(ottlspan.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, td ptrace.Traces) {
			forScopeSpans(td, func(rs ptrace.ResourceSpans, ss ptrace.ScopeSpans) {
				ss.Spans().RemoveIf(func(sp ptrace.Span) bool {
					return g.eval(ctx, ottlspan.NewTransformContext(rs, ss, sp))
				})
			})
		}, err
	case ctxSpanEvent:
		g, err := compile(ottlspanevent.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, td ptrace.Traces) {
			forScopeSpans(td, func(rs ptrace.ResourceSpans, ss ptrace.ScopeSpans) {
				for _, sp := range ss.Spans().All() {
					sp.Events().RemoveIf(func(ev ptrace.SpanEvent) bool {
						return g.eval(ctx, ottlspanevent.NewTransformContext(rs, ss, sp, ev))
					})
				}
			})
		}, err
	}
	return nil, badContext(p)
}

func forResourceSpans(td ptrace.Traces, fn func(ptrace.ResourceSpans)) {
	for _, rs := range td.ResourceSpans().All() {
		fn(rs)
	}
}

func forScopeSpans(td ptrace.Traces, fn func(ptrace.ResourceSpans, ptrace.ScopeSpans)) {
	for _, rs := range td.ResourceSpans().All() {
		for _, ss := range rs.ScopeSpans().All() {
			fn(rs, ss)
		}
	}
}

// pruneTraces drops scopes and resources a filter left without spans.
func pruneTraces(td ptrace.Traces) {
	td.ResourceSpans().RemoveIf(func(rs ptrace.ResourceSpans) bool {
		rs.ScopeSpans().RemoveIf(func(ss ptrace.ScopeSpans) bool { return ss.Spans().Len() == 0 })
		return rs.ScopeSpans().Len() == 0
	})
}

func metricsStep(p config.Processor, c *counters) (func(context.Context, pmetric.Metrics), error) {
	switch p.Context {
	case ctxResource:
		g, err := compile(ottlresource.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, md pmetric.Metrics) {
			md.ResourceMetrics().RemoveIf(func(rm pmetric.ResourceMetrics) bool {
				return g.eval(ctx, ottlresource.NewTransformContext(rm.Resource(), rm))
			})
		}, err
	case ctxScope:
		g, err := compile(ottlscope.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, md pmetric.Metrics) {
			for _, rm := range md.ResourceMetrics().All() {
				rm.ScopeMetrics().RemoveIf(func(sm pmetric.ScopeMetrics) bool {
					return g.eval(ctx, ottlscope.NewTransformContext(sm.Scope(), rm.Resource(), sm, rm))
				})
			}
		}, err
	case ctxMetric:
		g, err := compile(ottlmetric.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, md pmetric.Metrics) {
			forScopeMetrics(md, func(rm pmetric.ResourceMetrics, sm pmetric.ScopeMetrics) {
				sm.Metrics().RemoveIf(func(m pmetric.Metric) bool {
					return g.eval(ctx, ottlmetric.NewTransformContext(rm, sm, m))
				})
			})
		}, err
	case ctxDataPoint:
		g, err := compile(ottldatapoint.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, md pmetric.Metrics) {
			forScopeMetrics(md, func(rm pmetric.ResourceMetrics, sm pmetric.ScopeMetrics) {
				for _, m := range sm.Metrics().All() {
					dataPoints(m, func(dp any) bool {
						return g.eval(ctx, ottldatapoint.NewTransformContext(rm, sm, m, dp))
					})
				}
			})
		}, err
	}
	return nil, badContext(p)
}

func forScopeMetrics(md pmetric.Metrics, fn func(pmetric.ResourceMetrics, pmetric.ScopeMetrics)) {
	for _, rm := range md.ResourceMetrics().All() {
		for _, sm := range rm.ScopeMetrics().All() {
			fn(rm, sm)
		}
	}
}

// dataPoints calls drop for each data point and removes those it returns
// true for.
func dataPoints(m pmetric.Metric, drop func(dp any) bool) {
	switch m.Type() {
	case pmetric.MetricTypeGauge:
		m.Gauge().DataPoints().RemoveIf(func(dp pmetric.NumberDataPoint) bool { return drop(dp) })
	case pmetric.MetricTypeSum:
		m.Sum().DataPoints().RemoveIf(func(dp pmetric.NumberDataPoint) bool { return drop(dp) })
	case pmetric.MetricTypeHistogram:
		m.Histogram().DataPoints().RemoveIf(func(dp pmetric.HistogramDataPoint) bool { return drop(dp) })
	case pmetric.MetricTypeExponentialHistogram:
		m.ExponentialHistogram().DataPoints().RemoveIf(func(dp pmetric.ExponentialHistogramDataPoint) bool {
			return drop(dp)
		})
	case pmetric.MetricTypeSummary:
		m.Summary().DataPoints().RemoveIf(func(dp pmetric.SummaryDataPoint) bool { return drop(dp) })
	case pmetric.MetricTypeEmpty:
	}
}

func pointCount(m pmetric.Metric) int {
	n := 0
	dataPoints(m, func(any) bool { n++; return false })
	return n
}

// pruneMetrics drops metrics, scopes and resources a filter left empty.
func pruneMetrics(md pmetric.Metrics) {
	md.ResourceMetrics().RemoveIf(func(rm pmetric.ResourceMetrics) bool {
		rm.ScopeMetrics().RemoveIf(func(sm pmetric.ScopeMetrics) bool {
			sm.Metrics().RemoveIf(func(m pmetric.Metric) bool { return pointCount(m) == 0 })
			return sm.Metrics().Len() == 0
		})
		return rm.ScopeMetrics().Len() == 0
	})
}

func logsStep(p config.Processor, c *counters) (func(context.Context, plog.Logs), error) {
	switch p.Context {
	case ctxResource:
		g, err := compile(ottlresource.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, ld plog.Logs) {
			ld.ResourceLogs().RemoveIf(func(rl plog.ResourceLogs) bool {
				return g.eval(ctx, ottlresource.NewTransformContext(rl.Resource(), rl))
			})
		}, err
	case ctxScope:
		g, err := compile(ottlscope.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, ld plog.Logs) {
			for _, rl := range ld.ResourceLogs().All() {
				rl.ScopeLogs().RemoveIf(func(sl plog.ScopeLogs) bool {
					return g.eval(ctx, ottlscope.NewTransformContext(sl.Scope(), rl.Resource(), sl, rl))
				})
			}
		}, err
	case ctxLog:
		g, err := compile(ottllog.NewParser, p.Type, p.Statements, p.Conditions, c)
		return func(ctx context.Context, ld plog.Logs) {
			for _, rl := range ld.ResourceLogs().All() {
				for _, sl := range rl.ScopeLogs().All() {
					sl.LogRecords().RemoveIf(func(lr plog.LogRecord) bool {
						return g.eval(ctx, ottllog.NewTransformContext(rl, sl, lr))
					})
				}
			}
		}, err
	}
	return nil, badContext(p)
}

// pruneLogs drops scopes and resources a filter left without records.
func pruneLogs(ld plog.Logs) {
	ld.ResourceLogs().RemoveIf(func(rl plog.ResourceLogs) bool {
		rl.ScopeLogs().RemoveIf(func(sl plog.ScopeLogs) bool { return sl.LogRecords().Len() == 0 })
		return rl.ScopeLogs().Len() == 0
	})
}
