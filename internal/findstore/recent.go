package findstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/gzip"

	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
)

// The copies of an item can go to different analyzers, or to an analyzer
// before and after a restart. Each analyzer writes the keys of its recent
// items to a file and reads the files of the others
// (docs/analyzer.md#duplicate-window).

const (
	// shareEvery is the longest time between two exchanges. A short window
	// has a shorter one, else the keys leave it before the exchange.
	shareEvery = 30 * time.Second
	sharesOf   = 6 // exchanges in one window
	// recentSlack is how long a file stays after the window: for a slow
	// analyzer and for clocks that do not agree.
	recentSlack = 2 * time.Minute
	recentMax   = 256 << 20
	recentReads = 8 // at the same time
)

// recentKeys is one file: the keys in columns, which compress better.
type recentKeys struct {
	Version    int      `json:"version"`
	Keys       []uint64 `json:"keys"`
	At         []int64  `json:"at"`
	Partitions []int    `json:"partitions"`
}

func (s *Store) recentDir() string { return s.prefix + "window/" }

// Share writes the new keys of the duplicate window and reads the keys of
// the other analyzers, when it is time or when last is true. It returns the
// partitions with items that are now duplicates.
func (s *Store) Share(ctx context.Context, last bool) (changed []int, err error) {
	window := s.p.Dups.Settings().Window.D()
	now := time.Now()
	if !last && now.Sub(s.shared) < min(shareEvery, window/sharesOf) {
		return nil, nil
	}
	werr := s.writeRecent(ctx, now)
	ks, rerr := s.readRecent(ctx, now.Add(-window-recentSlack))
	if err := errors.Join(werr, rerr); err == nil {
		s.shared = now
	}
	return s.p.Dups.AddKeys(ks), errors.Join(werr, rerr)
}

func (s *Store) writeRecent(ctx context.Context, now time.Time) error {
	ks := s.p.Dups.TakeKeys()
	if len(ks) == 0 {
		return nil
	}
	f := recentKeys{Version: Version}
	for _, k := range ks {
		f.Keys, f.At, f.Partitions = append(f.Keys, k.Key), append(f.At, k.At), append(f.Partitions, k.Partition)
	}
	key := fmt.Sprintf("%s%020d-%s.json.gz", s.recentDir(), now.UnixNano(), rand.Text())
	data, err := encode(f)
	if err == nil {
		_, err = s.st.Create(ctx, key, data)
	}
	if err != nil {
		s.p.Dups.GiveBack(ks)
		return fmt.Errorf("write the recent items: %w", err)
	}
	s.read[key] = true
	return nil
}

// readRecent returns the keys of the files that it did not read before. It
// removes the files from before old.
func (s *Store) readRecent(ctx context.Context, old time.Time) ([]duplicates.Key, error) {
	objs, err := objstore.ListAll(ctx, s.st, s.recentDir())
	if err != nil {
		return nil, fmt.Errorf("list the recent items: %w", err)
	}
	read := map[string]bool{}
	var todo []string
	for _, o := range objs {
		name, _, _ := strings.Cut(strings.TrimPrefix(o.Key, s.recentDir()), "-")
		switch at, err := strconv.ParseInt(name, 10, 64); {
		case err != nil: // not a file of an analyzer
		case at < old.UnixNano():
			if err := s.st.Delete(ctx, o.Key); err != nil {
				slog.WarnContext(ctx, "findings: remove the recent items", "key", o.Key, "err", err)
			}
		case s.read[o.Key]:
			read[o.Key] = true
		default:
			todo = append(todo, o.Key)
		}
	}
	files, errs := make([][]duplicates.Key, len(todo)), make([]error, len(todo))
	par.Each(len(todo), recentReads, func(i int) { files[i], errs[i] = readKeys(ctx, s.st, todo[i]) })
	var out []duplicates.Key
	for i, key := range todo {
		switch {
		case isLost(errs[i]): // another analyzer removed it, or it is damaged
			slog.WarnContext(ctx, "findings: skip the recent items", "key", key, "err", errs[i])
			errs[i] = nil
			read[key] = true
		case errs[i] == nil:
			out = append(out, files[i]...)
			read[key] = true
		}
	}
	s.read = read
	return out, errors.Join(errs...)
}

func readKeys(ctx context.Context, st objstore.Store, key string) ([]duplicates.Key, error) {
	b, _, err := st.Get(ctx, key, recentMax)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("%w %s: %w", errBad, key, err)
	}
	var f recentKeys
	if err := json.NewDecoder(io.LimitReader(zr, recentMax)).Decode(&f); err != nil {
		return nil, fmt.Errorf("%w %s: %w", errBad, key, err)
	}
	if f.Version != Version || len(f.At) != len(f.Keys) || len(f.Partitions) != len(f.Keys) {
		return nil, fmt.Errorf("%w %s", errBad, key)
	}
	out := make([]duplicates.Key, len(f.Keys))
	for i := range out {
		out[i] = duplicates.Key{Key: f.Keys[i], At: f.At[i], Partition: f.Partitions[i]}
	}
	return out, nil
}
