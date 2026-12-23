package objstore_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/opstat"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

const testKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func cipher(t *testing.T, key string, previous ...string) *storage.Cipher {
	t.Helper()
	c, err := storage.NewCipher("shared_storage", storage.Encryption{Key: key, PreviousKeys: previous})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// An encrypted store keeps the contract of the store.
func TestSealedConformance(t *testing.T) {
	c := cipher(t, testKey)
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) {
			objstoretest.Run(t, func() objstore.Store { return objstore.Seal(open(), c) })
		})
	}
}

// A metered store keeps the contract, and counts each request.
func TestMeteredConformance(t *testing.T) {
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) {
			objstoretest.Run(t, func() objstore.Store { return objstore.Meter(open()) })
		})
	}
	f, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	broken := &objstoretest.Faulty{Store: f}
	st := objstore.Meter(broken)
	count := func(op, res string) uint64 {
		for _, p := range opstat.Storage.Points() {
			if p.Labels[0] == op && p.Labels[1] == res {
				return p.Count
			}
		}
		return 0
	}
	ctx := t.Context()
	put, missing, conflict := count("put", "ok"), count("get", "not_found"), count("create", "conflict")
	failed, written, read := count("get", "error"), opstat.StorageWritten.Load(), opstat.StorageRead.Load()
	if _, err := st.Put(ctx, "a", []byte("12345")); err != nil {
		t.Fatal(err)
	}
	_, _, _ = st.Get(ctx, "a", 100)
	_, _, _ = st.Get(ctx, "b", 100)
	_, _ = st.Create(ctx, "a", []byte("x"))
	broken.SetFail(func(string, string) error { return errors.New("down") })
	_, _, _ = st.Get(ctx, "a", 100)
	if count("put", "ok") != put+1 || count("get", "not_found") != missing+1 || count("create", "conflict") != conflict+1 ||
		count("get", "error") != failed+1 {
		t.Errorf("counts %+v", opstat.Storage.Points())
	}
	if opstat.StorageWritten.Load() != written+5 || opstat.StorageRead.Load() != read+5 || opstat.StorageInFlight.Load() != 0 {
		t.Error("bytes or requests in flight")
	}
}

// The bytes on disk are encrypted; a store without the key cannot read
// them, and a rotation reads the old data.
func TestSealedAtRest(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	f, err := objstore.NewFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	if objstore.Seal(f, nil) != objstore.Store(f) {
		t.Error("a nil cipher wraps the store")
	}
	st := objstore.Seal(f, cipher(t, testKey))
	secret := []byte("a span attribute: password=hunter2")
	if _, err := st.Create(ctx, "a/b", secret); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("hunter2")) {
		t.Error("plaintext on disk")
	}
	if _, _, err := f.Get(ctx, "a/b", 1<<10); err != nil {
		t.Fatal(err)
	}
	other := objstore.Seal(f, cipher(t, "ZmVkY2JhOTg3NjU0MzIxMGZlZGNiYTk4NzY1NDMyMTA="))
	if _, _, err := other.Get(ctx, "a/b", 1<<10); err == nil {
		t.Error("read with another key")
	}
	rotated := objstore.Seal(f, cipher(t, "ZmVkY2JhOTg3NjU0MzIxMGZlZGNiYTk4NzY1NDMyMTA=", testKey))
	got, _, err := rotated.Get(ctx, "a/b", int64(len(secret)))
	if err != nil || !bytes.Equal(got, secret) {
		t.Errorf("rotated read: %q %v", got, err)
	}
	if _, err := f.Put(ctx, "plain", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Get(ctx, "plain", 10); err == nil {
		t.Error("plaintext read without allow_plaintext")
	}
	if _, _, err := st.Get(ctx, "a/b", 3); !errors.Is(err, objstore.ErrTooLarge) {
		t.Errorf("size limit: %v", err)
	}
}
