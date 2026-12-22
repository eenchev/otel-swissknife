package cluster

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// recentVersion is the version of a recent record.
const recentVersion = 1

// maxRecent limits a recent record, stored and decoded.
const maxRecent = 64 << 20

// keepRecent is how long the record of an analyzer that does not write any
// more stays.
const keepRecent = 24 * time.Hour

// recent is the record of an analyzer with the newest items of its live
// tails (docs/cluster.md#live-tails-on-main). Each write replaces it.
type recent struct {
	Version  int              `json:"version"`
	Identity storage.Identity `json:"identity"`
	Tails    []recentTail     `json:"tails"`
}

type recentTail struct {
	ID    string            `json:"id"`
	Meta  json.RawMessage   `json:"meta"`
	Items []json.RawMessage `json:"items"`
}

// RecentStore keeps the recent records: an analyzer writes its own, Main
// reads all. One goroutine uses it.
type RecentStore struct {
	st     objstore.Store
	tenant string
	enc    *zstd.Encoder
	dec    *zstd.Decoder
	// sum is of the last record that Publish wrote.
	sum [sha256.Size]byte
	// etags and parts are the records that Load read, by key.
	etags map[string]string
	parts map[string][]storage.Capture
}

// NewRecentStore returns the recent store of tenant.
func NewRecentStore(st objstore.Store, tenant string) (*RecentStore, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(maxRecent))
	if err != nil {
		return nil, err
	}
	return &RecentStore{
		st: st, tenant: tenant, enc: enc, dec: dec, etags: map[string]string{}, parts: map[string][]storage.Capture{},
	}, nil
}

func (s *RecentStore) prefix() string { return "recent/v1/" + s.tenant + "/" }

func (s *RecentStore) key(instance string) string { return s.prefix() + instance + ".json.zst" }

// Publish writes the tails of the analyzer id, when they changed.
func (s *RecentStore) Publish(ctx context.Context, id storage.Identity, tails []storage.Capture) error {
	if len(tails) == 0 {
		return nil
	}
	if err := objstore.CheckPart("instance", id.Ingestor); err != nil {
		return err
	}
	r := recent{Version: recentVersion, Identity: id}
	for _, c := range tails {
		t := recentTail{ID: c.ID, Meta: c.Meta, Items: make([]json.RawMessage, 0, len(c.Items))}
		for _, it := range c.Items {
			t.Items = append(t.Items, it.Data)
		}
		r.Tails = append(r.Tails, t)
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if sum == s.sum {
		return nil
	}
	if _, err := s.st.Put(ctx, s.key(id.Ingestor), s.enc.EncodeAll(data, nil)); err != nil {
		return err
	}
	s.sum = sum
	return nil
}

// Remove removes the record of instance, when the analyzer stops.
func (s *RecentStore) Remove(ctx context.Context, instance string) error {
	return s.st.Delete(ctx, s.key(instance))
}

// Load reads the records that changed since the last Load. It returns the
// tails of all analyzers, or nothing when no record changed.
func (s *RecentStore) Load(ctx context.Context, now time.Time) ([]storage.Capture, error) {
	objs, err := objstore.ListAll(ctx, s.st, s.prefix())
	if err != nil {
		return nil, err
	}
	var todo []objstore.Object
	stored := map[string]bool{}
	for _, o := range objs {
		if now.Sub(o.Modified) > keepRecent {
			if err := s.st.Delete(ctx, o.Key); err != nil {
				slog.WarnContext(ctx, "recent items: remove an old record", "key", o.Key, "err", err)
			}
			continue
		}
		stored[o.Key] = true
		if tag := version(o); s.etags[o.Key] != tag {
			todo = append(todo, o)
		}
	}
	for k := range s.parts {
		if !stored[k] {
			delete(s.parts, k)
			delete(s.etags, k)
		}
	}
	read, errs := make([][]storage.Capture, len(todo)), make([]error, len(todo))
	par.Each(len(todo), liveParallel, func(i int) { read[i], errs[i] = s.read(ctx, todo[i].Key) })
	changed := false
	for i, o := range todo {
		if errs[i] == nil {
			s.etags[o.Key], s.parts[o.Key], changed = version(o), read[i], true
		}
	}
	var out []storage.Capture
	if changed {
		for _, ps := range s.parts {
			out = append(out, ps...)
		}
	}
	return out, errors.Join(errs...)
}

// version tells the versions of an object apart, also when the list has no
// ETags.
func version(o objstore.Object) string {
	return fmt.Sprintf("%s/%d/%d", o.ETag, o.Size, o.Modified.UnixNano())
}

func (s *RecentStore) read(ctx context.Context, key string) ([]storage.Capture, error) {
	stored, _, err := s.st.Get(ctx, key, maxRecent)
	if err != nil {
		return nil, err
	}
	data, err := s.dec.DecodeAll(stored, nil)
	if err != nil {
		return nil, fmt.Errorf("recent items: %s: %w", key, err)
	}
	var r recent
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("recent items: %s: %w", key, err)
	}
	if r.Version != recentVersion || key != s.key(r.Identity.Ingestor) {
		return nil, fmt.Errorf("recent items: %s: not a record of version %d", key, recentVersion)
	}
	var out []storage.Capture
	for _, t := range r.Tails {
		c := storage.Capture{ID: t.ID, Origin: r.Identity, Meta: t.Meta}
		for _, raw := range t.Items {
			it, err := storage.NewItem(raw)
			if err != nil {
				return nil, fmt.Errorf("recent items: %s: %w", key, err)
			}
			c.Items = append(c.Items, it)
		}
		out = append(out, c)
	}
	return out, nil
}
