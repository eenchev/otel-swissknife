package spanmetrics

import (
	"cmp"
	"slices"
)

// selfTimes gives the self time of each span as the connector computes
// it: the duration without the union of the child intervals, each
// clipped to the span. A trace with a span ID two times has no self
// times. A trace with a root span and a span whose parent is missing is
// not complete: it has no self times either.
func selfTimes(spans []*Span) valueFunc {
	byTrace := map[string][]*Span{}
	for _, sp := range spans {
		if sp.TraceID != "" && !allZero(sp.TraceID) {
			byTrace[sp.TraceID] = append(byTrace[sp.TraceID], sp)
		}
	}
	self := map[*Span]int64{}
	for _, tr := range byTrace {
		traceSelfTimes(tr, self)
	}
	return func(sp *Span, unitMs float64) (float64, bool) {
		ns, ok := self[sp]
		return float64(ns) / (unitMs * 1e6), ok
	}
}

func traceSelfTimes(spans []*Span, out map[*Span]int64) {
	byID := map[string]*Span{}
	for _, sp := range spans {
		if sp.SpanID == "" || allZero(sp.SpanID) {
			continue
		}
		if byID[sp.SpanID] != nil {
			return
		}
		byID[sp.SpanID] = sp
	}
	children := map[*Span][]*Span{}
	root, missing := false, false
	for _, sp := range byID {
		if sp.ParentID == "" || allZero(sp.ParentID) {
			root = true
			continue
		}
		p := byID[sp.ParentID]
		if p == nil {
			missing = true
			continue
		}
		children[p] = append(children[p], sp)
	}
	if root && missing {
		return
	}
	for _, sp := range byID {
		if sp.End < sp.Start {
			continue
		}
		out[sp] = max(sp.End-sp.Start-covered(sp, children[sp]), 0)
	}
}

// covered is the length of the union of the child intervals, each
// clipped to the parent.
func covered(p *Span, kids []*Span) int64 {
	type iv struct{ a, b int64 }
	var ivs []iv
	for _, c := range kids {
		a, b := max(c.Start, p.Start), min(c.End, p.End)
		if b > a {
			ivs = append(ivs, iv{a, b})
		}
	}
	slices.SortFunc(ivs, func(x, y iv) int { return cmp.Or(cmp.Compare(x.a, y.a), cmp.Compare(x.b, y.b)) })
	var total, curA, curB int64
	for i, v := range ivs {
		switch {
		case i == 0:
			curA, curB = v.a, v.b
		case v.a <= curB:
			curB = max(curB, v.b)
		default:
			total += curB - curA
			curA, curB = v.a, v.b
		}
	}
	if len(ivs) > 0 {
		total += curB - curA
	}
	return total
}

func allZero(hex string) bool {
	for _, c := range hex {
		if c != '0' {
			return false
		}
	}
	return true
}
