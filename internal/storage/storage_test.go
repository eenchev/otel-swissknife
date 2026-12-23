package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// testW is the writer of the tests that use one writer.
var testW = Identity{Tenant: DefaultTenant, Part: Part{Ingestor: "test", Boot: "20260101T000000Z-000000"}}

// one reads a capture that has one partition.
func one(st Store, id string) (Capture, error) {
	parts, err := st.GetRange(id, time.Time{}, time.Time{})
	if err != nil {
		return Capture{}, err
	}
	if len(parts) != 1 {
		return Capture{}, fmt.Errorf("capture %s has %d partitions", id, len(parts))
	}
	return parts[0], nil
}

func item(seq uint64, at time.Time) Item {
	return Item{Seq: seq, Time: at, Data: json.RawMessage(fmt.Sprintf(
		`{"seq":%d,"captured":%q,"name":"n%d"}`, seq, at.Format(time.RFC3339Nano), seq))}
}

func capture(id string, seqs ...uint64) Capture {
	c := Capture{ID: id, Meta: json.RawMessage(`{"spec":{"id":"` + id + `"},"stored":3}`)}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, s := range seqs {
		c.Items = append(c.Items, item(s, base.Add(time.Duration(s)*time.Second)))
	}
	return c
}

func seqs(c Capture) []uint64 {
	out := make([]uint64, 0, len(c.Items))
	for _, it := range c.Items {
		out = append(out, it.Seq)
	}
	return out
}

func load(t *testing.T, st Store) map[string]Capture {
	t.Helper()
	caps, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Capture{}
	for _, c := range caps {
		out[c.ID] = c
	}
	return out
}

// contract checks what every store must do.
func contract(t *testing.T, st Store) {
	t.Helper()
	if got := load(t, st); len(got) != 0 {
		t.Fatalf("new store has %v", got)
	}
	if err := st.Save(capture("a", 3, 2, 1)); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(capture("b", 4)); err != nil {
		t.Fatal(err)
	}
	// A later save replaces the items: 1 goes, 5 and 6 come.
	if err := st.Save(capture("a", 6, 5, 3, 2)); err != nil {
		t.Fatal(err)
	}
	got := load(t, st)
	if fmt.Sprint(seqs(got["a"])) != "[6 5 3 2]" || fmt.Sprint(seqs(got["b"])) != "[4]" {
		t.Fatalf("loaded %v", got)
	}
	checkStats(t, st)
	a := got["a"]
	var meta map[string]any
	if err := json.Unmarshal(a.Meta, &meta); err != nil || meta["stored"] != 3.0 || meta["records"] != nil {
		t.Errorf("meta %s %v", a.Meta, err)
	}
	if !a.Items[0].Time.Equal(capture("a", 6).Items[0].Time) {
		t.Errorf("time %v", a.Items[0].Time)
	}
	if r := Range(a.Items, a.Items[2].Time, a.Items[0].Time); fmt.Sprint(seqs(Capture{Items: r})) != "[3 5]" {
		t.Errorf("range %v", seqs(Capture{Items: r}))
	}
	if c, err := one(st, "a"); err != nil || len(c.Items) != 4 || c.ID != "a" {
		t.Errorf("get: %v %v", c, err)
	}
	if _, err := one(st, "never"); !errors.Is(err, ErrNotFound) {
		t.Errorf("get unknown: %v", err)
	}
	// An empty capture keeps its metadata.
	if err := st.Save(capture("b")); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("never"); err != nil {
		t.Errorf("delete unknown: %v", err)
	}
	got = load(t, st)
	if _, ok := got["a"]; ok || len(got["b"].Items) != 0 || len(got) != 1 {
		t.Errorf("after delete %v", got)
	}
	if err := st.Close(); err != nil {
		t.Error(err)
	}
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	contract(t, NewFile(dir, testW))
	// A manifest that does not decode is reported; the others load.
	_ = os.MkdirAll(filepath.Join(dir, "bad"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "bad", "manifest.json"), []byte("{"), 0o600)
	caps, err := NewFile(dir, testW).Load()
	if err == nil || len(caps) != 1 {
		t.Errorf("bad file: %v %v", caps, err)
	}
}

func TestSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x", "c.db")
	st, err := OpenSQLite(path, testW)
	if err != nil {
		t.Fatal(err)
	}
	contract(t, st)
	// The data stays in the file.
	st, _ = OpenSQLite(path, testW)
	defer st.Close()
	if got := load(t, st); len(got) != 1 {
		t.Errorf("reopened %v", got)
	}
}

func TestS3(t *testing.T) {
	backend := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	defer srv.Close()
	if err := backend.CreateBucket("osk"); err != nil {
		t.Fatal(err)
	}
	cfg := S3Config{Endpoint: srv.URL, Bucket: "osk", Prefix: "p/", AccessKey: "k", SecretKey: "s", PathStyle: true, Region: "us-east-1"}
	st, err := OpenS3(cfg, testW)
	if err != nil {
		t.Fatal(err)
	}
	contract(t, st)
	cfg.Bucket = "missing"
	st, _ = OpenS3(cfg, testW)
	if _, err := st.Load(); err == nil {
		t.Error("missing bucket: no error")
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		cfg  Config
		dir  string
		want string
	}{
		{Config{}, "", "<nil>"},
		{Config{}, dir, "*storage.Segments"},
		{Config{Type: TypeSQLite}, dir, "*storage.SQLite"},
		{Config{Type: TypeS3, S3: &S3Config{Bucket: "b", Endpoint: "localhost:9000", Insecure: true}}, "", "*storage.Segments"},
	} {
		if err := tc.cfg.Validate(tc.dir); err != nil {
			t.Fatal(err)
		}
		st, err := Open(tc.cfg, tc.dir, testW)
		got := fmt.Sprintf("%T", st)
		if st == nil {
			got = "<nil>"
		}
		if err != nil || got != tc.want {
			t.Errorf("%+v: %T %v", tc.cfg, st, err)
		}
	}
	for _, bad := range []Config{{Type: "disk"}, {Type: TypeSQLite}, {Type: TypeS3}} {
		if err := bad.Validate(""); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if _, err := Open(Config{Type: TypeSQLite, SQLitePath: "/dev/null/x/c.db"}, "", testW); err == nil {
		t.Error("bad sqlite path accepted")
	}
}

// A stored capture over the read cap is skipped with ErrTooLarge; the
// others load.
func TestReadCap(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir, testW)
	if err := f.Save(capture("small", 1)); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(capture("big", 1, 2, 3, 4, 5, 6, 7, 8)); err != nil {
		t.Fatal(err)
	}
	small := itemsSize(capture("small", 1).Items) + 10 // the cap counts the items
	f.max = small
	caps, err := f.Load()
	if !errors.Is(err, ErrTooLarge) || len(caps) != 1 || caps[0].ID != "small" {
		t.Errorf("file load: %v %v", caps, err)
	}
	if _, err := one(f, "big"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("file get: %v", err)
	}

	backend := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	defer srv.Close()
	if err := backend.CreateBucket("osk"); err != nil {
		t.Fatal(err)
	}
	st, err := OpenS3(S3Config{Endpoint: srv.URL, Bucket: "osk", AccessKey: "k", SecretKey: "s", PathStyle: true, Region: "us-east-1"}, testW)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Capture{capture("small", 1), capture("big", 1, 2, 3, 4, 5, 6, 7, 8)} {
		if err := st.Save(c); err != nil {
			t.Fatal(err)
		}
	}
	st.max = small
	caps, err = st.Load()
	if !errors.Is(err, ErrTooLarge) || len(caps) != 1 || caps[0].ID != "small" {
		t.Errorf("s3 load: %v %v", caps, err)
	}
	if _, err := one(st, "big"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("s3 get: %v", err)
	}
	if _, err := readCapped(strings.NewReader("123456"), -1, 5); !errors.Is(err, ErrTooLarge) {
		t.Errorf("unknown size: %v", err)
	}
}

// checkStats: a holds 6 5 3 2 (segments can keep expired items), b holds 4.
func checkStats(t *testing.T, st Store) {
	t.Helper()
	s, err := st.Stats()
	if err != nil || len(s.Captures) != 2 || s.Type == "" {
		t.Fatalf("stats %+v %v", s, err)
	}
	a, b := s.Captures[0], s.Captures[1]
	six := capture("a", 6).Items[0].Time
	if a.ID != "a" || a.Items < 4 || a.Bytes <= 0 || !a.To.Equal(six) || a.From.After(six) {
		t.Errorf("stats a %+v", a)
	}
	if b.ID != "b" || b.Items != 1 || !b.From.Equal(b.To) {
		t.Errorf("stats b %+v", b)
	}
}

func TestServerSide(t *testing.T) {
	for _, c := range []S3Config{{}, {SSE: SSES3}, {SSE: SSEKMS}, {SSE: SSEKMS, SSEKMSKeyID: "k"}} {
		if _, err := c.ServerSide(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, c := range []S3Config{{SSE: "x"}, {SSEKMSKeyID: "k"}, {SSE: SSES3, SSEKMSKeyID: "k"}} {
		if _, err := c.ServerSide(); err == nil {
			t.Errorf("%+v: no error", c)
		}
	}
	if err := (&Config{Type: TypeS3, S3: &S3Config{Bucket: "b", SSE: "x"}}).Validate(""); err == nil {
		t.Error("bad sse accepted")
	}
}

func TestCipher(t *testing.T) {
	if c, err := NewCipher("x", Encryption{}); c != nil || err != nil {
		t.Errorf("no key: %v %v", c, err)
	}
	k := "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	c, err := NewCipher("x", Encryption{Key: k})
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := c.Seal([]byte("abc"))
	if len(enc) != 3+c.Overhead() {
		t.Errorf("overhead %d, sealed %d", c.Overhead(), len(enc))
	}
	if p, err := c.Open(enc); err != nil || string(p) != "abc" {
		t.Errorf("open %q %v", p, err)
	}
	if _, err := NewCipher("shared_storage", Encryption{Key: "bad"}); err == nil ||
		!strings.Contains(err.Error(), "shared_storage.encryption.key") {
		t.Errorf("bad key: %v", err)
	}
	if r, _ := NewCipher("x", Encryption{PreviousKeys: []string{k}}); r.Overhead() != 0 {
		t.Error("read-only cipher has overhead")
	}
}

// The quick read of the seq and the time gives what a decoding gives, also
// for data in another order.
func TestNewItem(t *testing.T) {
	at := time.Date(2026, 12, 22, 1, 2, 3, 456, time.UTC)
	const ts = `"2026-12-22T01:02:03.000000456Z"`
	for data, quick := range map[string]bool{
		`{"seq":7,"captured":` + ts + `,"signal":"logs"}`:                    true,
		`{"captured":` + ts + `,"seq":7}`:                                    false,
		`{"seq":7, "captured":` + ts + `}`:                                   false,
		`{"seq":7,"x":{"a":1,"captured":"no"},"captured":` + ts + `}`:        false,
		`{"delivery":{"seq":1,"captured":""},"seq":7,"captured":` + ts + `}`: false,
	} {
		if _, _, ok := quickHead([]byte(data)); ok != quick {
			t.Errorf("%s: quick = %v", data, ok)
		}
		it, err := NewItem([]byte(data))
		if err != nil || it.Seq != 7 || !it.Time.Equal(at) {
			t.Errorf("%s: %d %s %v", data, it.Seq, it.Time, err)
		}
	}
	if _, err := NewItem([]byte(`{"seq":7`)); err == nil {
		t.Error("broken data accepted")
	}
}
