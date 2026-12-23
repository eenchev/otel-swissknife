package findstore

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

func dups(s *Store, part int) uint64 {
	n := uint64(0)
	for _, x := range s.Detectors(part).Dups.Report("").Sources {
		n += x.Duplicates
	}
	return n
}

func recentFiles(t *testing.T, e *env) []objstore.Object {
	t.Helper()
	objs, err := objstore.ListAll(t.Context(), e.st, "findings/v1/default/window/")
	if err != nil {
		t.Fatal(err)
	}
	return objs
}

func claim(t *testing.T, s *Store, part int, epoch uint64, id string) {
	t.Helper()
	if _, _, err := s.Claim(t.Context(), lease(part, epoch, id)); err != nil {
		t.Fatal(err)
	}
}

func share(t *testing.T, s *Store) []int {
	t.Helper()
	changed, err := s.Share(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

// Two analyzers find the copies that each other has, and a new holder of a
// partition those from before its claim.
func TestShare(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	b, pb := e.store(t)
	claim(t, a, 0, 1, "an-1")
	claim(t, b, 1, 1, "an-2")
	feed(t, pa, a, 0)
	feed(t, pb, b, 1)
	if got := share(t, a); got != nil {
		t.Errorf("changed %v before the other analyzer wrote", got)
	}
	if got := share(t, b); !slices.Equal(got, []int{1}) {
		t.Errorf("changed %v, want 1", got)
	}
	if share(t, a) != nil || share(t, b) != nil || dups(a, 0) != 0 || dups(b, 1) != 1 {
		t.Errorf("duplicates %d and %d, want 0 and 1", dups(a, 0), dups(b, 1))
	}
	if n := len(recentFiles(t, e)); n != 2 {
		t.Errorf("%d files, want one of each analyzer", n)
	}

	// The next holder has the same item in its window through the file.
	if err := a.Commit(t.Context(), lease(0, 1, "an-1"), nil); err != nil {
		t.Fatal(err)
	}
	c, pc := e.store(t)
	claim(t, c, 0, 2, "an-3")
	feed(t, pc, c, 0)
	if got := share(t, c); !slices.Equal(got, []int{0}) || dups(c, 0) != 1 {
		t.Errorf("after a claim: changed %v, %d duplicates, want 1", got, dups(c, 0))
	}
}

// The exchange has its own rhythm, and idle analyzers write nothing.
func TestShareRhythm(t *testing.T) {
	e := newEnv(t)
	s, p := e.store(t)
	claim(t, s, 0, 1, "an-1")
	do := func() {
		t.Helper()
		if _, err := s.Share(t.Context(), false); err != nil {
			t.Fatal(err)
		}
	}
	do()
	feed(t, p, s, 0)
	do()
	if n := len(recentFiles(t, e)); n != 0 {
		t.Errorf("%d files before the time", n)
	}
	if err := p.SetDuplicates(config.Duplicates{Window: config.Duration(time.Nanosecond)}); err != nil {
		t.Fatal(err)
	}
	do()
	do()
	if n := len(recentFiles(t, e)); n != 1 {
		t.Errorf("%d files, want 1", n)
	}
}

// Keys of a failed write go with the next one, a file that cannot be read
// comes again, a damaged one does not, and old files go away.
func TestShareErrors(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	b, pb := e.store(t)
	claim(t, a, 0, 1, "an-1")
	claim(t, b, 1, 1, "an-2")
	feed(t, pa, a, 0)
	feed(t, pb, b, 1)
	fail := func(op string) {
		e.st.Fail = func(o, key string) error {
			if o == op && strings.Contains(key, "/window/") {
				return errors.New("storage down")
			}
			return nil
		}
	}
	for _, op := range []string{"create", "list"} {
		fail(op)
		if _, err := a.Share(t.Context(), true); err == nil {
			t.Errorf("no error when %s fails", op)
		}
	}
	e.st.Fail = nil
	share(t, a)
	old := fmt.Sprintf("findings/v1/default/window/%020d-x.json.gz", time.Now().Add(-time.Hour).UnixNano())
	bad := fmt.Sprintf("findings/v1/default/window/%020d-x.json.gz", time.Now().UnixNano())
	for _, key := range []string{old, bad} {
		if _, err := e.st.Create(t.Context(), key, []byte("no gzip")); err != nil {
			t.Fatal(err)
		}
	}
	fail("get")
	if _, err := b.Share(t.Context(), true); err == nil {
		t.Error("no error when get fails")
	}
	e.st.Fail = nil
	if got := share(t, b); !slices.Equal(got, []int{1}) || dups(b, 1) != 1 {
		t.Errorf("changed %v, %d duplicates, want 1", got, dups(b, 1))
	}
	if slices.ContainsFunc(recentFiles(t, e), func(o objstore.Object) bool { return o.Key == old }) {
		t.Error("the old file is still there")
	}
}
