package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// The audit of the desired settings. A publish and its audit are two
// objects, and the storage has no transaction for both. Thus the settings
// document holds the audit of its own version (record.Change), written in
// the same conditional write. The record in changes/ is a copy, whose key
// comes from the id of the change: to write it again is safe. The copy of
// version n is there before version n+1 replaces the document.

// ChangeKeep is how long Main keeps the audit of the changes.
const ChangeKeep = 30 * 24 * time.Hour

// Change is the audit of one change: who, when, which version and which
// fields, for which ingestors. It has no values: settings can be
// sensitive.
type Change struct {
	ID       string    `json:"id"`
	Scope    string    `json:"scope"`
	Instance string    `json:"instance,omitempty"`
	Version  uint64    `json:"version"`
	Actor    string    `json:"actor"`
	Time     time.Time `json:"time"`
	Fields   []string  `json:"fields"`
	Affected []string  `json:"affected"`
	// Preflight is the candidate that was checked before the publish;
	// Forced is a publish anyway, with the instances that did not say ok.
	Preflight string   `json:"preflight,omitempty"`
	Forced    bool     `json:"forced,omitempty"`
	Failing   []string `json:"failing,omitempty"`
}

// Note is who made a change and how it was checked, for the audit.
type Note struct {
	Actor     string
	Affected  []string
	Preflight string
	Forced    bool
	Failing   []string
}

// newChange makes the audit of the version next. Its id sorts the newest
// first.
func newChange(next Desired, note Note, fields []string) *Change {
	var r [4]byte
	_, _ = rand.Read(r[:])
	return &Change{
		ID:    fmt.Sprintf("%019d-%s", math.MaxInt64-next.Updated.UnixNano(), hex.EncodeToString(r[:])),
		Scope: next.Scope, Instance: next.Instance, Version: next.Version, Actor: next.Actor, Time: next.Updated,
		Fields: fields, Affected: note.Affected,
		Preflight: note.Preflight, Forced: note.Forced, Failing: note.Failing,
	}
}

// fieldsOf names the fields that differ between a and b.
func fieldsOf(a, b config.DesiredSettings) []string {
	ja, jb := fieldMap(a), fieldMap(b)
	var out []string
	for k, v := range jb {
		if ja[k] != v {
			out = append(out, k)
		}
	}
	for k := range ja {
		if _, ok := jb[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// fieldMap is the JSON of each field of s, the receivers and
// destinations by name ("destinations.<name>").
func fieldMap(s config.DesiredSettings) map[string]string {
	out := map[string]string{}
	put := func(k string, v any) {
		if b, err := json.Marshal(v); err == nil {
			out[k] = string(b)
		}
	}
	if s.ResponseMode != nil {
		put("response_mode", s.ResponseMode)
	}
	if s.Processors != nil {
		put("processors", s.Processors)
	}
	if s.Sampling != nil {
		put("sampling", s.Sampling)
	}
	if s.SelfMetrics != nil {
		put("self_metrics", s.SelfMetrics)
	}
	for k, v := range s.Receivers {
		put("receivers."+k, v)
	}
	for k, v := range s.Destinations {
		put("destinations."+k, v)
	}
	for k, v := range s.Blackholes {
		put("blackholes."+k, v)
	}
	if s.Limits != nil {
		put("limits", s.Limits)
	}
	if s.Duplicates != nil {
		put("duplicates", s.Duplicates)
	}
	if s.ClockSkew != nil {
		put("clock_skew", s.ClockSkew)
	}
	return out
}

func (d *DesiredStore) changeKey(id string) string { return d.prefix() + "changes/" + id + ".json" }

// ensureAudit writes the audit record of ch when it is not there. Only
// versions of an older release have no change in their document, and a
// change older than ChangeKeep needs no record.
func (d *DesiredStore) ensureAudit(ctx context.Context, ch *Change, now time.Time) error {
	if ch == nil || now.Sub(ch.Time) > ChangeKeep {
		return nil
	}
	b, err := json.Marshal(ch)
	if err != nil {
		return err
	}
	_, err = d.st.Create(ctx, d.changeKey(ch.ID), b)
	if err == nil || errors.Is(err, objstore.ErrExists) {
		return nil
	}
	if _, herr := d.st.Head(ctx, d.changeKey(ch.ID)); herr == nil {
		return nil // written, but the answer was lost
	}
	return err
}

// Changes are the newest changes of both roles, at most limit. It writes
// the audit records that a failed publish left out, and removes the
// changes older than ChangeKeep. A storage error is an error: a list with
// a gap would look complete.
func (d *DesiredStore) Changes(ctx context.Context, limit int, now time.Time) ([]Change, error) {
	pending, err := d.pendingChanges(ctx, now)
	if err != nil {
		return nil, err
	}
	objs, err := objstore.ListAll(ctx, d.st, d.prefix()+"changes/")
	if err != nil {
		return nil, err
	}
	var out []Change
	for _, o := range objs {
		if t := changeTime(o.Key); !t.IsZero() && now.Sub(t) > ChangeKeep {
			_ = d.st.Delete(ctx, o.Key)
			continue
		}
		if len(out) >= limit {
			continue
		}
		b, _, err := d.st.Get(ctx, o.Key, desiredMaxBytes)
		if errors.Is(err, objstore.ErrNotFound) {
			continue // removed in the meantime
		}
		if err != nil {
			return nil, err
		}
		var ch Change
		if err := json.Unmarshal(b, &ch); err != nil {
			slog.WarnContext(ctx, "desired settings: unreadable audit record", "key", o.Key, "err", err)
			continue
		}
		delete(pending, ch.ID)
		out = append(out, ch)
	}
	for _, ch := range pending { // the storage refused the record again
		out = append(out, ch)
	}
	slices.SortFunc(out, func(a, b Change) int { return strings.Compare(a.ID, b.ID) })
	return out[:min(limit, len(out))], nil
}

// pendingChanges reads the change in the settings document of each scope
// of both roles, and writes the audit records that are missing. It
// returns the changes by id.
func (d *DesiredStore) pendingChanges(ctx context.Context, now time.Time) (map[string]Change, error) {
	out := map[string]Change{}
	for _, role := range []string{registry.RoleIngestor, registry.RoleAnalyzer} {
		rd := &DesiredStore{st: d.st, tenant: d.tenant, role: role}
		ids, err := rd.Overrides(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range append([]string{""}, ids...) {
			_, ch, _, err := rd.load(ctx, id)
			if err != nil && !errors.Is(err, errSettings) {
				return nil, err
			}
			if ch == nil || now.Sub(ch.Time) > ChangeKeep {
				continue
			}
			out[ch.ID] = *ch
			if err := rd.ensureAudit(ctx, ch, now); err != nil {
				slog.WarnContext(ctx, "desired settings: write the audit record", "change", ch.ID, "err", err)
			}
		}
	}
	return out, nil
}

// changeTime is the time in the key of a change.
func changeTime(key string) time.Time {
	base := key[strings.LastIndexByte(key, '/')+1:]
	n, err := strconv.ParseInt(strings.SplitN(base, "-", 2)[0], 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(0, math.MaxInt64-n)
}
