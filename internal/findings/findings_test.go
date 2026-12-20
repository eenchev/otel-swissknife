package findings

import (
	"cmp"
	"testing"
)

type row struct {
	K string
	N int
}

func TestTable(t *testing.T) {
	tb := New[string, row](2)
	for _, k := range []string{"a", "b", "a", "c"} {
		if r := tb.Row(k, 3, func() *row { return &row{K: k} }); r != nil {
			r.N++
		}
	}
	if tb.Len() != 2 || tb.Overflow() != 3 {
		t.Errorf("len %d overflow %d", tb.Len(), tb.Overflow())
	}
	rows := tb.Rows(nil, nil, func(a, b row) int { return cmp.Compare(b.N, a.N) })
	if len(rows) != 2 || rows[0].K != "a" || rows[0].N != 2 {
		t.Errorf("rows %+v", rows)
	}
	only := tb.Rows(func(r *row) bool { return r.K == "b" }, func(r row) row { r.N = 9; return r },
		func(_, _ row) int { return 0 })
	if len(only) != 1 || only[0].N != 9 {
		t.Errorf("filtered %+v", only)
	}
	n := 0
	tb.Each(func(r *row) { n += r.N })
	if n != 3 {
		t.Errorf("each sum %d", n)
	}
	tb.Remove(func(r *row) bool { return r.K == "b" })
	if tb.Len() != 1 {
		t.Errorf("len %d after remove", tb.Len())
	}
	tb.Reset()
	if tb.Len() != 0 || tb.Overflow() != 0 || tb.Rows(nil, nil, func(_, _ row) int { return 0 }) == nil {
		t.Error("reset")
	}
}

func TestAddService(t *testing.T) {
	var l []string
	for _, s := range []string{"", "a", "a", "b", "c", "d", "e", "f"} {
		l = AddService(l, s)
	}
	if len(l) != MaxServices || l[0] != "a" || l[1] != "b" {
		t.Errorf("services %v", l)
	}
}
