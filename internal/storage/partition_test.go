package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

func writer(t *testing.T, instance string) Identity {
	t.Helper()
	id, err := NewIdentity(instance, "")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// sharedSegments opens segment stores of different writers on one
// backend: a folder, or a bucket of an S3-compatible server.
func sharedSegments(t *testing.T) map[string]func(Identity) *Segments {
	t.Helper()
	dir := t.TempDir()
	backend := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	if err := backend.CreateBucket("osk"); err != nil {
		t.Fatal(err)
	}
	cfg := S3Config{Endpoint: srv.URL, Bucket: "osk", Prefix: "p/", AccessKey: "k", SecretKey: "s", PathStyle: true, Region: "us-east-1"}
	return map[string]func(Identity) *Segments{
		"file": func(w Identity) *Segments { return NewFile(dir, w) },
		"s3": func(w Identity) *Segments {
			s, err := OpenS3(cfg, w)
			if err != nil {
				t.Fatal(err)
			}
			return s
		},
	}
}

// Two writers of one capture write disjoint keys, and a save of one
// never changes the blobs of the other.
func TestPartitionKeysDisjoint(t *testing.T) {
	for name, open := range sharedSegments(t) {
		t.Run(name, func(t *testing.T) {
			a, b := open(writer(t, "a")), open(writer(t, "b"))
			a.segSize, b.segSize = 100, 100
			for n := uint64(1); n <= 6; n++ {
				if err := a.Save(newest(1, n)); err != nil {
					t.Fatal(err)
				}
				if err := b.Save(newest(1, n)); err != nil { // the same seqs
					t.Fatal(err)
				}
			}
			keysOf := func(s *Segments, p Part) []string {
				list, err := s.b.list(prefix("a", p))
				if err != nil {
					t.Fatal(err)
				}
				out := make([]string, 0, len(list))
				for _, x := range list {
					out = append(out, x.key)
				}
				return out
			}
			ka, kb := keysOf(a, a.w.Part), keysOf(b, b.w.Part)
			if len(ka) < 3 || len(ka) != len(kb) {
				t.Fatalf("keys %v %v", ka, kb)
			}
			for _, k := range ka {
				if slices.Contains(kb, k) {
					t.Errorf("key %s in both partitions", k)
				}
			}
			before, _ := b.b.get(manifestKey("a", b.w.Part), 1<<20)
			if err := a.Save(newest(2, 9)); err != nil {
				t.Fatal(err)
			}
			if err := a.Delete("never"); err != nil {
				t.Fatal(err)
			}
			after, _ := b.b.get(manifestKey("a", b.w.Part), 1<<20)
			if !bytes.Equal(before, after) || !slices.Equal(kb, keysOf(b, b.w.Part)) {
				t.Error("a save of a changed b's partition")
			}
			parts, err := open(writer(t, "reader")).GetRange("a", time.Time{}, time.Time{})
			if err != nil || len(parts) != 2 || fmt.Sprint(seqs(parts[0])) != "[9 8 7 6 5 4 3 2]" ||
				fmt.Sprint(seqs(parts[1])) != "[6 5 4 3 2 1]" {
				t.Fatalf("parts %v", parts)
			}
			if parts[0].Origin.Ingestor != "a" || parts[1].Origin.Ingestor != "b" || parts[0].Origin.Tenant != DefaultTenant {
				t.Errorf("origins %+v %+v", parts[0].Origin, parts[1].Origin)
			}
			// Deleting one partition leaves the other.
			if err := a.DeletePartition("a", a.w.Part); err != nil {
				t.Fatal(err)
			}
			if ps, err := b.Partitions("a"); err != nil || len(ps) != 1 || ps[0].Ingestor != "b" || ps[0].Items != 6 {
				t.Errorf("after delete %+v %v", ps, err)
			}
		})
	}
}

// A write that stops (no manifest) leaves the committed data of its
// writer and of all other writers readable.
func TestPartitionFailedWrite(t *testing.T) {
	for name, open := range sharedSegments(t) {
		t.Run(name, func(t *testing.T) {
			a, b := open(writer(t, "a")), open(writer(t, "b"))
			for _, s := range []*Segments{a, b} {
				if err := s.Save(capture("c", 2, 1)); err != nil {
					t.Fatal(err)
				}
			}
			blobs := a.b
			a.b = &failBlobs{blobs: blobs, failOn: manifestName}
			if err := a.Save(capture("c", 4, 3, 2, 1)); err == nil {
				t.Fatal("no error")
			}
			// A first save of a new writer that stops after a segment.
			n := open(writer(t, "n"))
			n.b = &failBlobs{blobs: blobs, failOn: manifestName}
			if err := n.Save(capture("c", 7)); err == nil {
				t.Fatal("no error")
			}
			parts, err := open(writer(t, "reader")).GetRange("c", time.Time{}, time.Time{})
			if err != nil || len(parts) != 2 || fmt.Sprint(seqs(parts[0])) != "[2 1]" || fmt.Sprint(seqs(parts[1])) != "[2 1]" {
				t.Fatalf("parts %v %v", parts, err)
			}
			ps, _ := b.Partitions("c")
			if len(ps) != 3 || !ps[2].NoManifest || ps[2].Ingestor != "n" {
				t.Errorf("partitions %+v", ps)
			}
		})
	}
}

// The layout before partitions reads as the zero partition, next to the
// partitions; a delete of it does not touch the partitions.
func TestLegacyLayout(t *testing.T) {
	for name, open := range sharedSegments(t) {
		t.Run(name, func(t *testing.T) {
			old := open(Identity{})
			writeLegacy(t, old, capture("c", 3, 2, 1))
			s := open(writer(t, "a"))
			if err := s.Save(capture("c", 5, 4)); err != nil {
				t.Fatal(err)
			}
			caps, err := s.Load()
			if err != nil || len(caps) != 2 || !caps[0].Origin.IsZero() || fmt.Sprint(seqs(caps[0])) != "[3 2 1]" {
				t.Fatalf("load %+v %v", caps, err)
			}
			st, err := s.Stats()
			if err != nil || len(st.Captures) != 1 || st.Captures[0].Items != 5 || len(st.Captures[0].Partitions) != 2 {
				t.Errorf("stats %+v %v", st, err)
			}
			if err := s.DeletePartition("c", Part{}); err != nil {
				t.Fatal(err)
			}
			if caps, _ := s.Load(); len(caps) != 1 || caps[0].Origin.Ingestor != "a" {
				t.Errorf("after legacy delete %+v", caps)
			}
		})
	}
}

// writeLegacy writes c in the layout before partitions (manifest 1).
func writeLegacy(t *testing.T, s *Segments, c Capture) {
	t.Helper()
	k := pkey{id: c.ID}
	items := slices.Clone(c.Items)
	slices.Reverse(items)
	g, err := s.writeSegment(k, items, itemsSize(items))
	if err != nil {
		t.Fatal(err)
	}
	m := fmt.Sprintf(`{"version":1,"meta":%s,"min_seq":%d,"segments":[%s]}`, c.Meta, items[0].Seq, mustJSON(t, g))
	if err := s.b.put(manifestKey(c.ID, Part{}), []byte(m)); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A database of the schema before partitions migrates in place: its data
// becomes the zero partition, and new saves go to the writer's partition.
func TestSQLiteMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	old := `
CREATE TABLE captures (id TEXT PRIMARY KEY, meta BLOB NOT NULL);
CREATE TABLE items (capture TEXT NOT NULL, seq INTEGER NOT NULL, time INTEGER NOT NULL, data BLOB NOT NULL, PRIMARY KEY (capture, seq));
CREATE INDEX items_time ON items (capture, time);
CREATE TABLE history (step INTEGER NOT NULL, time INTEGER NOT NULL, data BLOB NOT NULL, PRIMARY KEY (step, time));
INSERT INTO history VALUES (60, 1, x'7b7d');`
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, old); err != nil {
		t.Fatal(err)
	}
	c := capture("c", 2, 1)
	if _, err := db.ExecContext(ctx, `INSERT INTO captures VALUES (?, ?)`, c.ID, []byte(c.Meta)); err != nil {
		t.Fatal(err)
	}
	for _, it := range c.Items {
		if _, err := db.ExecContext(ctx, `INSERT INTO items VALUES (?, ?, ?, ?)`, c.ID, it.Seq, it.Time.UnixNano(), []byte(it.Data)); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	w := writer(t, "a")
	st, err := OpenSQLite(path, w)
	if err != nil {
		t.Fatal(err)
	}
	caps, err := st.Load()
	if err != nil || len(caps) != 1 || !caps[0].Origin.IsZero() || fmt.Sprint(seqs(caps[0])) != "[2 1]" {
		t.Fatalf("migrated %+v %v", caps, err)
	}
	if rows, err := st.Read(time.Minute, time.Time{}, time.Time{}); err != nil || len(rows) != 1 {
		t.Errorf("history after migration %v %v", rows, err)
	}
	var version int
	_ = st.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version)
	if version != sqliteVersion {
		t.Errorf("user_version %d", version)
	}
	if err := st.Save(capture("c", 2, 1)); err != nil { // the same seqs, another partition
		t.Fatal(err)
	}
	_ = st.Close()
	st, err = OpenSQLite(path, writer(t, "a")) // a restart: no new migration
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ps, err := st.Partitions("c")
	if err != nil || len(ps) != 2 || !ps[0].IsZero() || ps[1].Part != w.Part || ps[0].Items != 2 || ps[1].Items != 2 {
		t.Errorf("partitions %+v %v", ps, err)
	}
	if s, _ := st.Stats(); len(s.Captures) != 1 || s.Captures[0].Items != 4 || s.Writer.Ingestor != "a" {
		t.Errorf("stats %+v", s)
	}
	if err := st.DeletePartition("c", Part{}); err != nil {
		t.Fatal(err)
	}
	if c, err := st.ReadPartition("c", w.Part, time.Time{}, time.Time{}); err != nil || len(c.Items) != 2 || c.Origin.Tenant != DefaultTenant {
		t.Errorf("read partition %+v %v", c, err)
	}
	if _, err := st.ReadPartition("c", Part{}, time.Time{}, time.Time{}); err == nil {
		t.Error("deleted legacy partition reads")
	}
	// A newer schema is refused, not changed.
	_, _ = st.db.ExecContext(ctx, `PRAGMA user_version = 9`)
	if _, err := OpenSQLite(path, w); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("newer schema: %v", err)
	}
}

// Each ingestor owns its own SQLite database: two databases keep the
// same capture id with no conflict, and their partitions name their
// writers, ready to combine.
func TestSQLitePerIngestor(t *testing.T) {
	dir := t.TempDir()
	var all []Capture
	for _, name := range []string{"ing-1", "ing-2"} {
		st, err := OpenSQLite(filepath.Join(dir, name, "otel-swissknife.db"), writer(t, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Save(capture("c", 2, 1)); err != nil {
			t.Fatal(err)
		}
		caps, err := st.Load()
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, caps...)
		_ = st.Close()
	}
	if len(all) != 2 || all[0].Origin.Part == all[1].Origin.Part || all[0].ID != all[1].ID {
		t.Errorf("captures %+v", all)
	}
}

func TestNewIdentity(t *testing.T) {
	dir := t.TempDir()
	a, err := NewIdentity("", dir)
	if err != nil || !strings.HasPrefix(a.Ingestor, "osk-") || a.Tenant != DefaultTenant {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := NewIdentity("", dir) // a restart keeps the instance id
	if err != nil || b.Ingestor != a.Ingestor || b.Boot == a.Boot {
		t.Errorf("restart %+v %+v %v", a, b, err)
	}
	if c, _ := NewIdentity("", ""); c.Ingestor == a.Ingestor {
		t.Error("no data dir: same id")
	}
	if c, err := NewIdentity("ing-1", dir); err != nil || c.Ingestor != "ing-1" {
		t.Errorf("configured %+v %v", c, err)
	}
	for _, bad := range []string{"a/b", "..", strings.Repeat("x", 65), "a b"} {
		if _, err := NewIdentity(bad, ""); err == nil {
			t.Errorf("%q accepted", bad)
		}
		if err := (&Config{InstanceID: bad}).Validate(dir); err == nil {
			t.Errorf("config %q accepted", bad)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, instanceFile), []byte("bad id\n"), 0o600)
	if _, err := NewIdentity("", dir); err == nil {
		t.Error("bad stored id accepted")
	}
	if err := (Identity{}).check(); err == nil {
		t.Error("zero part checks")
	}
	if s := (Part{}).String(); s != "legacy" {
		t.Errorf("zero part %q", s)
	}
	if err := NewFile(t.TempDir(), Identity{}).Save(capture("c", 1)); err == nil {
		t.Error("a store without writer saved")
	}
}
