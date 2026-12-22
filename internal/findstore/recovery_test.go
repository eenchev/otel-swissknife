package findstore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

// committed is an env where an-a committed one PII hit in partition 0 at
// seq 3, and the commit record.
func committed(t *testing.T) (*env, *Store, Commit) {
	t.Helper()
	e := newEnv(t)
	a, pa := e.store(t)
	l := lease(0, 1, "an-a")
	if _, _, err := a.Claim(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	feed(t, pa, a, 0)
	if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 3}); err != nil {
		t.Fatal(err)
	}
	c := e.commit(t)
	return e, a, c
}

func (e *env) commit(t *testing.T) Commit {
	t.Helper()
	c, _, ok, err := ReadCommit(t.Context(), e.st, "findings/v1/default/p000/commit.json")
	if err != nil || !ok {
		t.Fatalf("commit record: %v %v", ok, err)
	}
	return c
}

func (e *env) bytes(t *testing.T, key string) []byte {
	t.Helper()
	b, _, err := e.st.Get(t.Context(), key, SnapshotMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (e *env) put(t *testing.T, key string, b []byte) {
	t.Helper()
	if _, err := e.st.Put(t.Context(), key, b); err != nil {
		t.Fatal(err)
	}
}

// The JSON of the snapshot is whole, but the checksum of its gzip data
// does not match: it must not give its counts.
func TestSnapshotChecksum(t *testing.T) {
	e, _, c := committed(t)
	b := e.bytes(t, c.Snapshot)
	b[len(b)-8] ^= 1 // the CRC-32
	e.put(t, c.Snapshot, b)
	if _, err := ReadSnapshot(t.Context(), e.st, c.Snapshot, 0); !errors.Is(err, errBad) {
		t.Fatalf("a damaged snapshot: %v, want errBad", err)
	}
	b[len(b)-8] ^= 1
	e.put(t, c.Snapshot, b)
	if _, err := ReadSnapshot(t.Context(), e.st, c.Snapshot, 1); !errors.Is(err, errBad) {
		t.Fatalf("a snapshot of another partition: %v, want errBad", err)
	}
}

// damageOnce gives a damaged body for the first read of a snapshot.
type damageOnce struct {
	objstore.Store
	reads int
}

func (s *damageOnce) Get(ctx context.Context, key string, n int64) ([]byte, objstore.Object, error) {
	b, o, err := s.Store.Get(ctx, key, n)
	if strings.Contains(key, "/snap/") {
		s.reads++
		if s.reads == 1 {
			return b[:len(b)/2], o, err
		}
	}
	return b, o, err
}

// One damaged read is no loss: the snapshot in the storage is good.
func TestDamagedReadIsNoLoss(t *testing.T) {
	e, _, _ := committed(t)
	e.st.Store = &damageOnce{Store: e.st.Store}
	b, _ := e.store(t)
	_, lost, err := b.Claim(t.Context(), lease(0, 2, "an-b"))
	if err != nil || lost || piiCount(b.Detectors(0)) != 1 {
		t.Errorf("claim: lost %v, %v, hits %d", lost, err, piiCount(b.Detectors(0)))
	}
}

// An older version does not read the records of a newer one as lost, and
// does not write over them.
func TestNewerVersionIsKept(t *testing.T) {
	for _, what := range []string{"snapshot", "commit"} {
		t.Run(what, func(t *testing.T) {
			e, a, c := committed(t)
			key, data := a.commitKey(0), []byte(`{"version":2}`)
			if what == "snapshot" {
				key = c.Snapshot
				var err error
				if data, err = encode(Snapshot{Version: Version + 1}); err != nil {
					t.Fatal(err)
				}
			}
			e.put(t, key, data)
			before := string(e.bytes(t, a.commitKey(0)))
			b, _ := e.store(t)
			if _, _, err := b.Claim(t.Context(), lease(0, 2, "an-b")); !errors.Is(err, errNewer) {
				t.Fatalf("claim: %v, want errNewer", err)
			}
			if got := string(e.bytes(t, a.commitKey(0))); got != before || !bytes.Equal(e.bytes(t, key), data) {
				t.Error("the claim changed the records of the newer version")
			}
		})
	}
}

// A damaged commit record stops the claim and stays. When an operator
// removes it, the newest snapshot applies, with its own marks.
func TestCommitRecordDamagedThenGone(t *testing.T) {
	e, a, _ := committed(t)
	e.put(t, a.commitKey(0), []byte("{"))
	b, _ := e.store(t)
	l := lease(0, 2, "an-b")
	if _, _, err := b.Claim(t.Context(), l); !errors.Is(err, errBad) {
		t.Fatalf("claim with a damaged record: %v, want errBad", err)
	}
	if got := string(e.bytes(t, a.commitKey(0))); got != "{" {
		t.Fatalf("the claim changed the damaged record: %q", got)
	}
	if err := e.st.Delete(t.Context(), a.commitKey(0)); err != nil {
		t.Fatal(err)
	}
	marks, lost, err := b.Claim(t.Context(), l)
	if err != nil || lost || marks[stream] != 3 || piiCount(b.Detectors(0)) != 1 {
		t.Errorf("claim from the newest snapshot: marks %v, lost %v, hits %d, %v", marks, lost, piiCount(b.Detectors(0)), err)
	}
	// Neither the record nor a good snapshot: a loss, with empty marks.
	e, a, c := committed(t)
	e.put(t, c.Snapshot, []byte("x"))
	if err := e.st.Delete(t.Context(), a.commitKey(0)); err != nil {
		t.Fatal(err)
	}
	b, _ = e.store(t)
	marks, lost, err = b.Claim(t.Context(), l)
	if err != nil || !lost || len(marks) != 0 || e.commit(t).Lost == nil {
		t.Errorf("claim without a good snapshot: marks %v, lost %v, %v", marks, lost, err)
	}
}

// The storage did the claim, but its answer was lost: the claim counts
// one time, at once or at the next try, and the holder can commit.
func TestClaimWithLostAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		lost    error
		readBad bool // the storage also fails the look at the record
	}{
		"timeout": {lost: context.DeadlineExceeded}, "conflict": {lost: objstore.ErrConflict},
		"timeout and no read": {lost: context.DeadlineExceeded, readBad: true},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, _ := committed(t)
			b, _ := e.store(t)
			l := lease(0, 2, "an-b")
			e.st.SetLose(func(_, key string) error {
				if !strings.HasSuffix(key, "/commit.json") {
					return nil
				}
				if tc.readBad {
					e.st.SetFail(func(op, _ string) error {
						if op == "get" {
							return objstoretest.ErrInjected
						}
						return nil
					})
				}
				return tc.lost
			})
			_, _, err := b.Claim(t.Context(), l)
			e.st.SetLose(nil)
			e.st.SetFail(nil)
			if (err != nil) != tc.readBad || errors.Is(err, archive.ErrLeaseLost) {
				t.Fatalf("first claim: %v", err)
			}
			if err != nil {
				if _, _, err := b.Claim(t.Context(), l); err != nil {
					t.Fatal(err)
				}
			}
			if c := e.commit(t); c.Resets != 2 || c.Epoch != 2 {
				t.Errorf("%d window resets after two claims, epoch %d", c.Resets, c.Epoch)
			}
			if err := b.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 4}); err != nil {
				t.Errorf("commit after the claim: %v", err)
			}
		})
	}
}

// An old holder commits between the read and the write of a claim, and
// removes the snapshot that the claim read: the claim fails and is no
// loss, and the next one has the findings.
func TestClaimRacesWithCommit(t *testing.T) {
	e, a, _ := committed(t)
	b, _ := e.store(t)
	raced := false
	e.st.SetFail(func(op, key string) error {
		if op == "get" && strings.Contains(key, "/snap/") && !raced {
			raced = true
			if err := a.Commit(t.Context(), lease(0, 1, "an-a"), map[archive.Stream]uint64{stream: 5}); err != nil {
				t.Error(err)
			}
		}
		return nil
	})
	l := lease(0, 2, "an-b")
	if _, _, err := b.Claim(t.Context(), l); !errors.Is(err, archive.ErrLeaseLost) {
		t.Fatalf("claim during a commit: %v, want ErrLeaseLost", err)
	}
	marks, lost, err := b.Claim(t.Context(), l)
	if err != nil || lost || marks[stream] != 5 || piiCount(b.Detectors(0)) != 1 || e.commit(t).Lost != nil {
		t.Errorf("next claim: marks %v, lost %v, %v", marks, lost, err)
	}
}

// Many failed commits keep a bounded list, and the damaged snapshot goes
// after lostKeep.
func TestBoundedLeftovers(t *testing.T) {
	e, a, c := committed(t)
	l := lease(0, 1, "an-a")
	e.st.SetFail(func(op, _ string) error {
		if op == "replace" {
			return objstoretest.ErrInjected
		}
		return nil
	})
	for range maxUnsure + 5 {
		if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 4}); err == nil {
			t.Fatal("commit without the record: no error")
		}
	}
	e.st.SetFail(nil)
	if n := len(a.parts[0].unsure); n != maxUnsure {
		t.Errorf("%d unsure snapshots, want %d", n, maxUnsure)
	}
	past := time.Now().Add(-2 * time.Hour)
	bad := a.snapDir(0) + "bad.json.gz"
	e.put(t, bad, []byte("x"))
	for _, k := range []string{bad, c.Snapshot} {
		if err := os.Chtimes(filepath.Join(e.dir, filepath.FromSlash(k)), past, past); err != nil {
			t.Fatal(err)
		}
	}
	rec := Commit{Partition: 0, Snapshot: c.Snapshot, Lost: &Loss{Snapshot: bad, Time: past}}
	a.cleanup(t.Context(), rec, time.Now())
	if _, err := e.st.Head(t.Context(), bad); err != nil {
		t.Errorf("the damaged snapshot is gone too early: %v", err)
	}
	a.cleanup(t.Context(), rec, time.Now().Add(lostKeep))
	if _, err := e.st.Head(t.Context(), bad); !errors.Is(err, objstore.ErrNotFound) {
		t.Errorf("the damaged snapshot after lostKeep: %v", err)
	}
}
