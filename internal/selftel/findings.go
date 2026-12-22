package selftel

import (
	"time"

	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
)

// ServicesFamily counts the services of the flows that sent items in the
// last minute.
func ServicesFamily(flows []pipemap.Flow, now time.Time) *Family {
	f := &Family{
		Name: "otel_swissknife_active_services", Help: "Services that sent items in the last minute, by signal.",
	}
	for _, sig := range model.AllSignals {
		f.add(float64(pipemap.Services(flows, sig, now)), "signal", string(sig))
	}
	return f
}

// detectorFamilies count the PII findings, the clock-skew items, the
// duplicates and the limit violations of each signal.
func detectorFamilies(totals pipeline.Totals) []*Family {
	piiF := &Family{
		Name: "otel_swissknife_pii_findings_total", Counter: true,
		Help: "Values that look like personal data or secrets, by signal and kind.",
	}
	skew := &Family{
		Name: "otel_swissknife_clock_skew_items_total", Counter: true,
		Help: "Items with a time ahead of the proxy clock, or later than the max delay, by signal and kind.",
	}
	dup := &Family{
		Name: "otel_swissknife_duplicate_items_total", Counter: true,
		Help: "Items received again in the duplicate window, by signal.",
	}
	chk := &Family{
		Name: "otel_swissknife_check_issues_total", Counter: true,
		Help: "Schema and semantic-convention problems (missing service.name, wrong types, deprecated or " +
			"bad names, invalid ids), by signal, rule and level.",
	}
	lim := &Family{
		Name: "otel_swissknife_limit_violations_total", Counter: true,
		Help: "Items and requests over a configured backend limit, by signal and rule.",
	}
	for _, sig := range model.AllSignals {
		s := string(sig)
		t := totals[sig]
		for _, kind := range pii.Kinds {
			piiF.add(float64(t.PII[kind]), "signal", s, "kind", kind)
		}
		skew.add(float64(t.Ahead), "signal", s, "kind", clockskew.StatusAhead)
		skew.add(float64(t.Late), "signal", s, "kind", clockskew.StatusLate)
		dup.add(float64(t.Duplicates), "signal", s)
		for _, rule := range checks.LimitRules {
			lim.add(float64(t.Limits[rule]), "signal", s, "rule", rule)
		}
		for _, rule := range checks.CheckRules {
			chk.add(float64(t.Checks[rule]), "signal", s, "rule", rule, "level", checks.Level(rule))
		}
	}
	return []*Family{piiF, skew, dup, chk, lim}
}
