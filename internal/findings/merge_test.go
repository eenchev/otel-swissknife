package findings

import (
	"cmp"
	"testing"
)

type mrow struct {
	k string
	n int
}

func TestMerge(t *testing.T) {
	got := Merge([][]mrow{{{"a", 1}, {"b", 5}}, {{"a", 7}}, nil},
		func(r *mrow) string { return r.k },
		func(d, s *mrow) { d.n += s.n },
		func(a, b mrow) int { return cmp.Compare(b.n, a.n) })
	if len(got) != 2 || got[0] != (mrow{"a", 8}) || got[1] != (mrow{"b", 5}) {
		t.Fatalf("merge: %+v", got)
	}
	if got := Merge[mrow](nil, nil, nil, func(_, _ mrow) int { return 0 }); got == nil {
		t.Fatal("never nil")
	}
	s := MergeServices([]string{"a", "b"}, []string{"b", "c", "d", "e", "f"})
	if len(s) != MaxServices || s[2] != "c" {
		t.Fatalf("services: %v", s)
	}
}
