package storage

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// countBlobs counts the reads of a blob store.
type countBlobs struct {
	blobs
	gets []string
}

func (c *countBlobs) get(key string, maxBytes int64) ([]byte, error) {
	c.gets = append(c.gets, key)
	return c.blobs.get(key, maxBytes)
}

// newest returns capture "a" with the items from..to, newest first.
func newest(from, to uint64) Capture {
	var s []uint64
	for i := to; i >= from && i > 0; i-- {
		s = append(s, i)
	}
	return capture("a", s...)
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	list, err := (&fileBlobs{dir: dir}).list("")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(list))
	for _, b := range list {
		out = append(out, b.key)
	}
	slices.Sort(out)
	return out
}

// segmentFiles lists the segments of capture "a" of testW.
func segmentFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, f := range files(t, dir) {
		if strings.HasPrefix(f, prefix("a", testW.Part)+"seg-") {
			out = append(out, f)
		}
	}
	return out
}

func TestSegmentsContract(t *testing.T) {
	f := NewFile(t.TempDir(), testW)
	f.segSize = 100 // one or two items per segment
	contract(t, f)
}

// Each save adds new items; a small last segment merges with them, so the
// count of segments grows with the size, not with the saves. A full
// segment never changes.
func TestSegmentsGrow(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir, testW)
	f.segSize = 5 * 57 // five items
	for n := uint64(1); n <= 23; n++ {
		if err := f.Save(newest(1, n)); err != nil {
			t.Fatal(err)
		}
	}
	segs := segmentFiles(t, dir)
	if len(segs) < 4 || len(segs) > 6 { // about 23 / 5
		t.Fatalf("segments %v", segs)
	}
	first := filepath.Join(dir, filepath.FromSlash(segs[0]))
	before, _ := os.ReadFile(first)
	if err := f.Save(newest(1, 24)); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(first)
	if !bytes.Equal(before, after) {
		t.Error("a full segment changed")
	}
	c, err := one(NewFile(dir, testW), "a")
	if err != nil || len(c.Items) != 24 || c.Items[0].Seq != 24 || c.Items[23].Seq != 1 {
		t.Fatalf("get %v %v", seqs(c), err)
	}
}

// Expired items are hidden at once; a segment goes when all its items
// expire.
func TestSegmentsExpire(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir, testW)
	f.segSize = 2 * 57
	if err := f.Save(newest(1, 6)); err != nil {
		t.Fatal(err)
	}
	if n := len(segmentFiles(t, dir)); n != 3 {
		t.Fatalf("segments %d", n)
	}
	if err := f.Save(newest(4, 6)); err != nil {
		t.Fatal(err)
	}
	if n := len(segmentFiles(t, dir)); n != 2 {
		t.Errorf("segments %v", segmentFiles(t, dir))
	}
	c, err := one(NewFile(dir, testW), "a")
	if err != nil || fmt.Sprint(seqs(c)) != "[6 5 4]" {
		t.Errorf("get %v %v", seqs(c), err)
	}
	// No items: all segments go, the metadata stays.
	if err := f.Save(capture("a")); err != nil {
		t.Fatal(err)
	}
	if n := len(segmentFiles(t, dir)); n != 0 {
		t.Errorf("segments %v", segmentFiles(t, dir))
	}
	if c, err := one(NewFile(dir, testW), "a"); err != nil || len(c.Items) != 0 || len(c.Meta) == 0 {
		t.Errorf("empty %v %v", c, err)
	}
}

// GetRange reads only the segments in the range.
func TestSegmentsRange(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir, testW)
	f.segSize = 2 * 57
	if err := f.Save(newest(1, 8)); err != nil {
		t.Fatal(err)
	}
	cb := &countBlobs{blobs: &fileBlobs{dir: dir}}
	g := newSegments(cb, TypeFile, testW)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c, err := g.ReadPartition("a", testW.Part, base.Add(3*time.Second), base.Add(5*time.Second))
	if err != nil || fmt.Sprint(seqs(c)) != "[4 3]" || c.Origin != testW {
		t.Fatalf("range %v %v %v", seqs(c), c.Origin, err)
	}
	if len(cb.gets) != 2 { // the manifest and the segment of 3 and 4
		t.Errorf("reads %v", cb.gets)
	}
	if _, err := g.GetRange("never", time.Time{}, time.Time{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

// A save that fails leaves segments that no manifest lists: the next
// save of the writer removes them. Load never removes a blob.
func TestSegmentsOrphans(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir, testW)
	if err := f.Save(capture("a", 1)); err != nil {
		t.Fatal(err)
	}
	fail := &failBlobs{blobs: f.b, failOn: manifestName}
	f.b = fail
	if err := f.Save(capture("a", 3, 2, 1)); err == nil {
		t.Fatal("the failed save is no error")
	}
	f.b = fail.blobs
	other := "b/" + "x/20260101T000000Z-000001/seg-y.jsonl.gz" // a save of another writer in progress
	if err := f.b.put(other, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := load(t, NewFile(dir, testW)); len(got) != 1 || fmt.Sprint(seqs(got["a"])) != "[1]" {
		t.Errorf("loaded %v", got)
	}
	if n := len(files(t, dir)); n != 4 { // a: manifest, 2 segments; b: 1 segment
		t.Errorf("files %v", files(t, dir))
	}
	if err := f.Save(capture("a", 4, 3, 2, 1)); err != nil {
		t.Fatal(err)
	}
	if got := files(t, dir); len(got) != 3 || got[0] != prefix("a", testW.Part)+manifestName || got[2] != other {
		t.Errorf("after save %v", got)
	}
	if err := f.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if got := files(t, dir); len(got) != 1 {
		t.Errorf("after delete %v", got)
	}
}

// failBlobs fails the puts of keys that end with failOn.
type failBlobs struct {
	blobs
	failOn string
}

func (f *failBlobs) put(key string, data []byte) error {
	if strings.HasSuffix(key, f.failOn) {
		return errors.New("put failed")
	}
	return f.blobs.put(key, data)
}

// Broken data is reported for its capture; the others load.
func TestSegmentsCorrupt(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir, testW)
	for _, id := range []string{"a", "b", "c"} {
		if err := f.Save(capture(id, 2, 1)); err != nil {
			t.Fatal(err)
		}
	}
	seg := filepath.Join(dir, filepath.FromSlash(segmentFiles(t, dir)[0]))
	_ = os.WriteFile(seg, []byte("not gzip"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, filepath.FromSlash(manifestKey("b", testW.Part))), []byte(`{"version":9}`), 0o600)
	caps, err := NewFile(dir, testW).Load()
	if len(caps) != 1 || caps[0].ID != "c" || err == nil ||
		!strings.Contains(err.Error(), "capture a") || !strings.Contains(err.Error(), "version 9") {
		t.Errorf("load %v %v", caps, err)
	}
	if err := f.Save(Capture{ID: "d", Meta: []byte(`{}`), Items: []Item{{Seq: 1, Data: []byte("{\n}")}}}); err == nil {
		t.Error("an item with a line break was saved")
	}
}

// An id is one folder, and a manifest names only segments of its capture:
// nothing reads, writes or deletes outside the store folder.
func TestSegmentsKeys(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "captures")
	f := NewFile(dir, testW)
	for _, id := range []string{"..", ".", "a/b", `a\b`} {
		if err := f.Save(capture(id, 1)); err == nil {
			t.Errorf("saved %q", id)
		}
		if _, err := one(f, id); err == nil {
			t.Errorf("read %q", id)
		}
		if err := f.Delete(id); err == nil {
			t.Errorf("deleted %q", id)
		}
	}
	if got := files(t, root); len(got) != 0 {
		t.Errorf("files %v", got)
	}
	victim := filepath.Join(root, "victim")
	_ = os.WriteFile(victim, []byte("x"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "a"), 0o750)
	m := `{"version":1,"meta":{},"segments":[{"name":"a/../../victim","first_seq":1,"last_seq":1,"items":1,"bytes":1}]}`
	_ = os.WriteFile(filepath.Join(dir, "a", manifestName), []byte(m), 0o600)
	if _, err := one(NewFile(dir, testW), "a"); err == nil || !strings.Contains(err.Error(), "not a segment") {
		t.Errorf("foreign segment: %v", err)
	}
	// The same in a partition: it does not read, and a save of its
	// writer does not delete the foreign key.
	p := filepath.Join(dir, filepath.FromSlash(manifestKey("a", testW.Part)))
	_ = os.MkdirAll(filepath.Dir(p), 0o750)
	m = `{"version":2,"ingestor_id":"test","boot_id":"` + testW.Boot + `","meta":{},` +
		`"segments":[{"name":"a/../../victim","first_seq":1,"last_seq":1,"items":1,"bytes":1}]}`
	_ = os.WriteFile(p, []byte(m), 0o600)
	if _, err := NewFile(dir, testW).ReadPartition("a", testW.Part, time.Time{}, time.Time{}); err == nil ||
		!strings.Contains(err.Error(), "not a segment") {
		t.Errorf("foreign segment in a partition: %v", err)
	}
	if err := NewFile(dir, testW).Save(capture("a", 5)); err == nil {
		t.Error("saved over a foreign segment")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("victim: %v", err)
	}
}

func newKey(t *testing.T) string {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k)
}

func openFile(t *testing.T, dir string, c Config) *Segments {
	t.Helper()
	if err := c.Validate(dir); err != nil {
		t.Fatal(err)
	}
	st, err := Open(c, dir, testW)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := st.(*Segments)
	if !ok {
		t.Fatalf("store %T", st)
	}
	return s
}

func TestSegmentsEncryption(t *testing.T) {
	dir := t.TempDir()
	k1, k2 := newKey(t), newKey(t)
	f := openFile(t, dir, Config{Encryption: Encryption{Key: k1}})
	contract(t, f)
	if err := f.Delete("b"); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(capture("a", 2, 1)); err != nil {
		t.Fatal(err)
	}
	for _, name := range files(t, filepath.Join(dir, "captures")) {
		b, _ := os.ReadFile(filepath.Join(dir, "captures", filepath.FromSlash(name)))
		if !bytes.HasPrefix(b, sealMagic) || bytes.Contains(b, []byte(`"spec"`)) {
			t.Errorf("%s is not encrypted", name)
		}
	}
	if s, err := f.Stats(); err != nil || !s.Encrypted || s.Type != TypeFile {
		t.Errorf("stats %+v %v", s, err)
	}
	// No key, or a wrong key: the capture does not load.
	for _, c := range []Config{{}, {Encryption: Encryption{Key: k2}}} {
		if caps, err := openFile(t, dir, c).Load(); len(caps) != 0 || err == nil {
			t.Errorf("%+v: %v %v", c, caps, err)
		}
		if s, err := openFile(t, dir, c).Stats(); err != nil || len(s.Captures) != 1 || s.Captures[0].Error == "" {
			t.Errorf("%+v: stats %+v %v", c, s, err)
		}
	}
	// Rotation: the old key reads, the next save writes with the new key.
	r := openFile(t, dir, Config{Encryption: Encryption{Key: k2, PreviousKeys: []string{k1}}})
	if got := load(t, r); fmt.Sprint(seqs(got["a"])) != "[2 1]" {
		t.Fatalf("rotated %v", got)
	}
	if err := r.Save(capture("a", 3, 2, 1)); err != nil {
		t.Fatal(err)
	}
	if got := load(t, openFile(t, dir, Config{Encryption: Encryption{Key: k2}})); fmt.Sprint(seqs(got["a"])) != "[3 2 1]" {
		t.Errorf("new key only %v", got)
	}
	// Off: the previous keys read, the save writes without encryption.
	off := openFile(t, dir, Config{Encryption: Encryption{PreviousKeys: []string{k2}}})
	load(t, off)
	if err := off.Save(capture("a", 3, 2, 1)); err != nil {
		t.Fatal(err)
	}
	if got := load(t, openFile(t, dir, Config{})); fmt.Sprint(seqs(got["a"])) != "[3 2 1]" {
		t.Errorf("plain %v", got)
	}
	// On again: plaintext loads only with allow_plaintext.
	if caps, err := openFile(t, dir, Config{Encryption: Encryption{Key: k1}}).Load(); len(caps) != 0 || !errors.Is(err, errPlaintext) {
		t.Errorf("plaintext refused: %v %v", caps, err)
	}
	on := openFile(t, dir, Config{Encryption: Encryption{Key: k1, AllowPlaintext: true}})
	load(t, on)
	if err := on.Save(capture("a", 3, 2, 1)); err != nil {
		t.Fatal(err)
	}
	if got := load(t, openFile(t, dir, Config{Encryption: Encryption{Key: k1}})); fmt.Sprint(seqs(got["a"])) != "[3 2 1]" {
		t.Errorf("encrypted again %v", got)
	}
}

func TestSealer(t *testing.T) {
	k := newKey(t)
	for _, bad := range []Config{
		{Encryption: Encryption{Key: "not base64!"}},
		{Encryption: Encryption{Key: base64.StdEncoding.EncodeToString([]byte("short"))}},
		{Encryption: Encryption{PreviousKeys: []string{"x"}}},
		{Type: TypeSQLite, SQLitePath: "x.db", Encryption: Encryption{Key: k}},
	} {
		if err := bad.Validate("/tmp"); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	s, err := newSealer(Config{Encryption: Encryption{Key: k}})
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := s.seal([]byte("hello"))
	sealed[len(sealed)-1] ^= 1
	if _, _, err := s.open(sealed); err == nil {
		t.Error("a changed blob decrypted")
	}
	for _, short := range [][]byte{sealMagic, append(slices.Clone(sealMagic), sealed[5:9]...)} {
		if _, _, err := s.open(short); err == nil {
			t.Errorf("short blob %q opened", short)
		}
	}
}

// replacing saves with the writer after the reader got the manifest: the
// writer deletes the small last segment that it merged.
type replacing struct {
	blobs
	save func()
}

func (r *replacing) get(key string, maxBytes int64) ([]byte, error) {
	b, err := r.blobs.get(key, maxBytes)
	if save := r.save; save != nil && strings.HasSuffix(key, manifestName) {
		r.save = nil
		save()
	}
	return b, err
}

// A reader that has the old manifest of another writer starts again with
// the new one.
func TestReadDuringSave(t *testing.T) {
	dir := t.TempDir()
	w := NewFile(dir, testW)
	if err := w.Save(newest(1, 2)); err != nil {
		t.Fatal(err)
	}
	other, err := NewIdentity("reader", "")
	if err != nil {
		t.Fatal(err)
	}
	r := NewFile(dir, other)
	r.b = &replacing{blobs: r.b, save: func() {
		if err := w.Save(newest(1, 3)); err != nil {
			t.Error(err)
		}
	}}
	caps, err := r.Load()
	if err != nil || len(caps) != 1 || len(caps[0].Items) != 3 {
		t.Errorf("load during a save: %v %+v", err, caps)
	}
}
