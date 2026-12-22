// Package objstoretest has the stores and the conformance test that all
// objstore backends must pass: a folder and an in-process S3 server.
package objstoretest

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Backends returns a new empty store of each backend, by name.
func Backends(tb testing.TB) map[string]func() objstore.Store {
	tb.Helper()
	backend := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	tb.Cleanup(srv.Close)
	var n atomic.Int64
	return map[string]func() objstore.Store{
		"file": func() objstore.Store {
			st, err := objstore.NewFile(tb.TempDir())
			if err != nil {
				tb.Fatal(err)
			}
			return st
		},
		"s3": func() objstore.Store {
			bucket := fmt.Sprintf("bucket%d", n.Add(1))
			if err := backend.CreateBucket(bucket); err != nil {
				tb.Fatal(err)
			}
			st, err := objstore.NewS3(storage.S3Config{
				Endpoint: srv.URL, Bucket: bucket, Prefix: "p/", AccessKey: "k", SecretKey: "s",
				PathStyle: true, Region: "us-east-1",
			}, "shared/")
			if err != nil {
				tb.Fatal(err)
			}
			return st
		},
	}
}

// Faulty wraps a store: Fail decides, before each call, whether the call
// fails (with the error it returns) instead of reaching the store.
type Faulty struct {
	objstore.Store
	mu   sync.Mutex
	Fail func(op, key string) error
	// Delay is the latency that each call gets first.
	Delay time.Duration
	lose  func(op, key string) error
}

// SetLose sets lose: after a create or a replace that the store did, the
// caller gets the error of lose in place of the answer (nil: the answer).
// A lost answer looks like a timeout, or like a conflict when the S3
// client repeated the write by itself.
func (f *Faulty) SetLose(lose func(op, key string) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lose = lose
}

// answer is the answer of a write that the store did, unless it is lost.
func (f *Faulty) answer(op, key string, o objstore.Object, err error) (objstore.Object, error) {
	f.mu.Lock()
	lose := f.lose
	f.mu.Unlock()
	if err != nil || lose == nil {
		return o, err
	}
	if err := lose(op, key); err != nil {
		return objstore.Object{}, err
	}
	return o, nil
}

func (f *Faulty) fail(ctx context.Context, op, key string) error {
	f.mu.Lock()
	fail, delay := f.Fail, f.Delay
	f.mu.Unlock()
	// The end of ctx ends the wait, as with a slow S3 store.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
	}
	if fail == nil {
		return nil
	}
	return fail(op, key)
}

// SetDelay changes Delay.
func (f *Faulty) SetDelay(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Delay = d
}

// SetFail changes Fail.
func (f *Faulty) SetFail(fn func(op, key string) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Fail = fn
}

// ErrInjected is the error of a failed call when Fail gives no other.
var ErrInjected = errors.New("injected failure")

// Get fails or waits as set, then calls the store.
func (f *Faulty) Get(ctx context.Context, key string, maxBytes int64) ([]byte, objstore.Object, error) {
	if err := f.fail(ctx, "get", key); err != nil {
		return nil, objstore.Object{}, err
	}
	return f.Store.Get(ctx, key, maxBytes)
}

// Head fails or waits as set, then calls the store.
func (f *Faulty) Head(ctx context.Context, key string) (objstore.Object, error) {
	if err := f.fail(ctx, "head", key); err != nil {
		return objstore.Object{}, err
	}
	return f.Store.Head(ctx, key)
}

// List fails or waits as set, then calls the store.
func (f *Faulty) List(ctx context.Context, prefix, startAfter string, limit int) ([]objstore.Object, error) {
	if err := f.fail(ctx, "list", prefix); err != nil {
		return nil, err
	}
	return f.Store.List(ctx, prefix, startAfter, limit)
}

// Dirs fails or waits as set, then calls the store.
func (f *Faulty) Dirs(ctx context.Context, prefix string) ([]string, error) {
	if err := f.fail(ctx, "dirs", prefix); err != nil {
		return nil, err
	}
	return f.Store.Dirs(ctx, prefix)
}

// Put fails or waits as set, then calls the store.
func (f *Faulty) Put(ctx context.Context, key string, data []byte) (objstore.Object, error) {
	if err := f.fail(ctx, "put", key); err != nil {
		return objstore.Object{}, err
	}
	return f.Store.Put(ctx, key, data)
}

// Create fails or waits as set, then calls the store.
func (f *Faulty) Create(ctx context.Context, key string, data []byte) (objstore.Object, error) {
	if err := f.fail(ctx, "create", key); err != nil {
		return objstore.Object{}, err
	}
	o, err := f.Store.Create(ctx, key, data)
	return f.answer("create", key, o, err)
}

// Replace fails or waits as set, then calls the store.
func (f *Faulty) Replace(ctx context.Context, key string, data []byte, etag string) (objstore.Object, error) {
	if err := f.fail(ctx, "replace", key); err != nil {
		return objstore.Object{}, err
	}
	o, err := f.Store.Replace(ctx, key, data, etag)
	return f.answer("replace", key, o, err)
}

// Delete fails or waits as set, then calls the store.
func (f *Faulty) Delete(ctx context.Context, key string) error {
	if err := f.fail(ctx, "delete", key); err != nil {
		return err
	}
	return f.Store.Delete(ctx, key)
}

// Run is the conformance test of one backend.
func Run(t *testing.T, open func() objstore.Store) {
	t.Helper()
	t.Run("create and get", func(t *testing.T) { testCreate(t, open()) })
	t.Run("replace", func(t *testing.T) { testReplace(t, open()) })
	t.Run("list and dirs", func(t *testing.T) { testList(t, open()) })
	t.Run("concurrent create", func(t *testing.T) { testConcurrent(t, open(), false) })
	t.Run("concurrent replace", func(t *testing.T) { testConcurrent(t, open(), true) })
	t.Run("bad keys", func(t *testing.T) { testBadKeys(t, open()) })
}

func testCreate(t *testing.T, st objstore.Store) {
	t.Helper()
	ctx := context.Background()
	if _, _, err := st.Get(ctx, "a/b", 10); !errors.Is(err, objstore.ErrNotFound) {
		t.Fatalf("get of a free key: %v", err)
	}
	if _, err := st.Head(ctx, "a/b"); !errors.Is(err, objstore.ErrNotFound) {
		t.Fatalf("head of a free key: %v", err)
	}
	o, err := st.Create(ctx, "a/b", []byte("one"))
	if err != nil || o.Size != 3 || o.ETag == "" {
		t.Fatalf("create: %+v %v", o, err)
	}
	if _, err := st.Create(ctx, "a/b", []byte("two")); !errors.Is(err, objstore.ErrExists) {
		t.Fatalf("second create: %v", err)
	}
	data, got, err := st.Get(ctx, "a/b", 3)
	if err != nil || string(data) != "one" || got.ETag != o.ETag {
		t.Fatalf("get: %q %+v %v (create %+v)", data, got, err, o)
	}
	if _, _, err := st.Get(ctx, "a/b", 2); !errors.Is(err, objstore.ErrTooLarge) {
		t.Fatalf("get over the limit: %v", err)
	}
	if h, err := st.Head(ctx, "a/b"); err != nil || h.ETag != o.ETag || h.Size != 3 {
		t.Fatalf("head: %+v %v", h, err)
	}
	testOverwrite(t, st)
}

// testOverwrite: Put replaces, Delete removes (twice is no error), and the
// key is free again.
func testOverwrite(t *testing.T, st objstore.Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Put(ctx, "a/b", []byte("three")); err != nil {
		t.Fatal(err)
	}
	if data, _, _ := st.Get(ctx, "a/b", 10); string(data) != "three" {
		t.Fatalf("after put: %q", data)
	}
	if err := st.Delete(ctx, "a/b"); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, "a/b"); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := st.Create(ctx, "a/b", []byte("again")); err != nil {
		t.Fatalf("create after delete: %v", err)
	}
}

func testReplace(t *testing.T, st objstore.Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Replace(ctx, "r", []byte("x"), "abc"); !errors.Is(err, objstore.ErrConflict) {
		t.Fatalf("replace of a free key: %v", err)
	}
	o, err := st.Create(ctx, "r", []byte("v1"))
	if err != nil {
		t.Fatal(err)
	}
	o2, err := st.Replace(ctx, "r", []byte("v2"), o.ETag)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if _, err := st.Replace(ctx, "r", []byte("v3"), o.ETag); !errors.Is(err, objstore.ErrConflict) {
		t.Fatalf("replace with an old etag: %v", err)
	}
	if _, err := st.Replace(ctx, "r", []byte("v3"), ""); !errors.Is(err, objstore.ErrConflict) {
		t.Fatalf("replace without etag: %v", err)
	}
	if _, err := st.Replace(ctx, "r", []byte("v3"), o2.ETag); err != nil {
		t.Fatalf("replace with the new etag: %v", err)
	}
}

func testList(t *testing.T, st objstore.Store) {
	t.Helper()
	ctx := context.Background()
	keys := []string{"x/a/1", "x/a/2", "x/a/3", "x/b/1", "x/c-d/1", "y/1"}
	for _, k := range keys {
		if _, err := st.Create(ctx, k, []byte(k)); err != nil {
			t.Fatal(err)
		}
	}
	got := names(t, st, "x/", "", 100)
	if want := "x/a/1 x/a/2 x/a/3 x/b/1 x/c-d/1"; got != want {
		t.Errorf("list x/: %q, want %q", got, want)
	}
	if got := names(t, st, "x/a/", "x/a/1", 1); got != "x/a/2" {
		t.Errorf("list after x/a/1, limit 1: %q", got)
	}
	if got := names(t, st, "x/a/", "x/a/3", 10); got != "" {
		t.Errorf("list after the last: %q", got)
	}
	if got := names(t, st, "z/", "", 10); got != "" {
		t.Errorf("list of an empty prefix: %q", got)
	}
	dirs, err := st.Dirs(ctx, "x/")
	if err != nil || strings.Join(dirs, " ") != "a b c-d" {
		t.Errorf("dirs: %v %v", dirs, err)
	}
	if dirs, err := st.Dirs(ctx, "none/"); err != nil || len(dirs) != 0 {
		t.Errorf("dirs of an empty prefix: %v %v", dirs, err)
	}
}

func names(t *testing.T, st objstore.Store, prefix, after string, limit int) string {
	t.Helper()
	objs, err := st.List(context.Background(), prefix, after, limit)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, o.Key)
	}
	return strings.Join(out, " ")
}

// testConcurrent: of many writers that race, exactly one wins each round.
func testConcurrent(t *testing.T, st objstore.Store, replace bool) {
	t.Helper()
	ctx := context.Background()
	o, err := st.Create(ctx, "base", []byte("0"))
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wins atomic.Int64
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			var err error
			if replace {
				_, err = st.Replace(ctx, "base", []byte(strconv.Itoa(i+1)), o.ETag)
			} else {
				_, err = st.Create(ctx, "race", []byte(strconv.Itoa(i)))
			}
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, objstore.ErrExists), errors.Is(err, objstore.ErrConflict):
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d writers won, want 1", wins.Load())
	}
}

func testBadKeys(t *testing.T, st objstore.Store) {
	t.Helper()
	ctx := context.Background()
	for _, k := range []string{"", "/a", "a//b", "a/../b", "..", `a\b`, "a/.osk-x"} {
		if _, err := st.Put(ctx, k, nil); err == nil {
			t.Errorf("put %q: no error", k)
		}
	}
}
