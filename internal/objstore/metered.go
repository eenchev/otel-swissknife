package objstore

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/opstat"
)

// metered counts the requests of a store for the self-metrics, and logs
// each one at the debug level. It is the innermost wrapper: the bytes are
// the stored ones.
type metered struct{ st Store }

// Meter wraps st with the counters of opstat.
func Meter(st Store) Store { return metered{st} }

// result is the result label of a request. A missing object and a lost
// conditional write are normal answers, not errors of the storage.
func result(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrExists), errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return opstat.Result(err)
}

// start begins one request; the caller runs the returned function with
// the result.
func start(ctx context.Context, op, key string) func(read, written int, err error) {
	t0 := time.Now()
	opstat.StorageInFlight.Add(1)
	return func(read, written int, err error) {
		d, res := time.Since(t0), result(err)
		opstat.StorageInFlight.Add(-1)
		opstat.Storage.Observe(d, op, res)
		opstat.StorageRead.Add(uint64(read)) //nolint:gosec // a length is not negative
		if err == nil {
			opstat.StorageWritten.Add(uint64(written)) //nolint:gosec // a length is not negative
		}
		if slog.Default().Enabled(ctx, slog.LevelDebug) {
			args := []any{"op", op, "key", key, "result", res, "duration", d}
			if err != nil {
				args = append(args, "err", err)
			}
			slog.DebugContext(ctx, "shared storage request", args...)
		}
	}
}

func (m metered) Get(ctx context.Context, key string, maxBytes int64) ([]byte, Object, error) {
	done := start(ctx, "get", key)
	data, o, err := m.st.Get(ctx, key, maxBytes)
	done(len(data), 0, err)
	return data, o, err
}

func (m metered) Head(ctx context.Context, key string) (Object, error) {
	done := start(ctx, "head", key)
	o, err := m.st.Head(ctx, key)
	done(0, 0, err)
	return o, err
}

func (m metered) Put(ctx context.Context, key string, data []byte) (Object, error) {
	done := start(ctx, "put", key)
	o, err := m.st.Put(ctx, key, data)
	done(0, len(data), err)
	return o, err
}

func (m metered) Create(ctx context.Context, key string, data []byte) (Object, error) {
	done := start(ctx, "create", key)
	o, err := m.st.Create(ctx, key, data)
	done(0, len(data), err)
	return o, err
}

func (m metered) Replace(ctx context.Context, key string, data []byte, etag string) (Object, error) {
	done := start(ctx, "replace", key)
	o, err := m.st.Replace(ctx, key, data, etag)
	done(0, len(data), err)
	return o, err
}

func (m metered) Delete(ctx context.Context, key string) error {
	done := start(ctx, "delete", key)
	err := m.st.Delete(ctx, key)
	done(0, 0, err)
	return err
}

func (m metered) List(ctx context.Context, prefix, startAfter string, limit int) ([]Object, error) {
	done := start(ctx, "list", prefix)
	os, err := m.st.List(ctx, prefix, startAfter, limit)
	done(0, 0, err)
	return os, err
}

func (m metered) Dirs(ctx context.Context, prefix string) ([]string, error) {
	done := start(ctx, "dirs", prefix)
	ds, err := m.st.Dirs(ctx, prefix)
	done(0, 0, err)
	return ds, err
}
