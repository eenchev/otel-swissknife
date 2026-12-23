package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// After one start with a new key, the previous key is not necessary: also
// the partitions of older boots and the stats history use the new key.
func TestKeyRotationOfOlderBoots(t *testing.T) {
	dir := t.TempDir()
	k1, k2 := newKey(t), newKey(t)
	at := time.Unix(1_700_000_000, 0).UTC()
	open := func(c Config, boot string) (Store, History) {
		t.Helper()
		st, err := Open(c, dir, Identity{Tenant: DefaultTenant, Part: Part{Ingestor: "a", Boot: boot}})
		if err != nil {
			t.Fatal(err)
		}
		h, err := OpenHistory(c, dir, st)
		if err != nil {
			t.Fatal(err)
		}
		return st, h
	}
	st, h := open(Config{}, "b0") // no encryption
	if err := st.Save(capture("c", 2, 1)); err != nil {
		t.Fatal(err)
	}
	if err := h.Append(time.Minute, []HistoryRow{{Time: at, Data: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	for i, step := range []struct{ change, after Config }{
		{Config{Encryption: Encryption{Key: k1, AllowPlaintext: true}}, Config{Encryption: Encryption{Key: k1}}},
		{Config{Encryption: Encryption{Key: k2, PreviousKeys: []string{k1}}}, Config{Encryption: Encryption{Key: k2}}},
		{Config{Encryption: Encryption{PreviousKeys: []string{k2}}}, Config{}},
	} {
		for _, c := range []Config{step.change, step.after} {
			st, h := open(c, fmt.Sprintf("b%d", i+1))
			caps, err := st.Load()
			if err != nil || len(caps) != 1 || len(caps[0].Items) != 2 {
				t.Fatalf("step %d: %+v %v", i, caps, err)
			}
			if rows, err := h.Read(time.Minute, time.Time{}, time.Time{}); err != nil || len(rows) != 1 {
				t.Fatalf("step %d: history %v %v", i, rows, err)
			}
		}
	}
}

// A file of a put that did not finish goes after some time.
func TestStaleTempFiles(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir, testW)
	if err := f.Save(capture("c", 1)); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Dir(filepath.Join(dir, files(t, dir)[0]))
	old, young := filepath.Join(folder, "seg-old.tmp"), filepath.Join(folder, "seg-young.tmp")
	for _, p := range []string{old, young} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * staleTmp)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("the stale file stays")
	}
	if _, err := os.Stat(young); err != nil {
		t.Error("the file of a put in progress is gone")
	}
}
