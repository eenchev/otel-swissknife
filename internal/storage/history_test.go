package storage

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

var histBase = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func hrow(minute int, v string) HistoryRow {
	return HistoryRow{Time: histBase.Add(time.Duration(minute) * time.Minute), Data: json.RawMessage(`{"v":"` + v + `"}`)}
}

func rowsText(rows []HistoryRow) string {
	var out strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&out, "%d=%s ", int(r.Time.Sub(histBase)/time.Minute), r.Data)
	}
	return out.String()
}

// historyContract checks what every history must do.
func historyContract(t *testing.T, h History) {
	t.Helper()
	if u, err := h.Usage(); err != nil || len(u) != 0 {
		t.Fatalf("new history: %v %v", u, err)
	}
	// Rows over two segments (60 rows of 1m each), out of order.
	if err := h.Append(time.Minute, []HistoryRow{hrow(1, "a"), hrow(59, "b"), hrow(61, "c")}); err != nil {
		t.Fatal(err)
	}
	if err := h.Append(time.Minute, []HistoryRow{hrow(0, "z"), hrow(59, "B")}); err != nil {
		t.Fatal(err)
	}
	if err := h.Append(time.Hour, []HistoryRow{{Time: histBase, Data: json.RawMessage(`{"h":1}`)}}); err != nil {
		t.Fatal(err)
	}
	got, err := h.Read(time.Minute, time.Time{}, time.Time{})
	if err != nil || rowsText(got) != `0={"v":"z"} 1={"v":"a"} 59={"v":"B"} 61={"v":"c"} ` {
		t.Fatalf("read all: %s %v", rowsText(got), err)
	}
	got, _ = h.Read(time.Minute, histBase.Add(time.Minute), histBase.Add(61*time.Minute))
	if rowsText(got) != `1={"v":"a"} 59={"v":"B"} ` {
		t.Errorf("read range: %s", rowsText(got))
	}
	if got, _ := h.Read(time.Hour, time.Time{}, time.Time{}); len(got) != 1 {
		t.Errorf("hour rows %v", got)
	}
	u, err := h.Usage()
	if err != nil || len(u) != 2 || u[0].Step != time.Minute || u[1].Step != time.Hour || u[0].Bytes <= 0 ||
		!u[0].From.Equal(histBase) {
		t.Errorf("usage %+v %v", u, err)
	}
	// Prune hides (or removes) the rows before the time.
	if err := h.Prune(time.Minute, histBase.Add(60*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _ = h.Read(time.Minute, histBase.Add(60*time.Minute), time.Time{})
	if rowsText(got) != `61={"v":"c"} ` {
		t.Errorf("after prune: %s", rowsText(got))
	}
	if got, _ := h.Read(time.Hour, time.Time{}, time.Time{}); len(got) != 1 {
		t.Errorf("prune of 1m changed 1h: %v", got)
	}
	if err := h.Clear(); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.Read(time.Minute, time.Time{}, time.Time{}); len(got) != 0 {
		t.Errorf("after clear: %s", rowsText(got))
	}
}

func TestMemHistory(t *testing.T) { historyContract(t, NewMemHistory()) }

func TestFileHistory(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHistory(Config{Type: TypeFile}, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	historyContract(t, h)
	// The rows stay after a restart; the open segment is read again.
	_ = h.Append(time.Minute, []HistoryRow{hrow(0, "a")})
	h2, _ := OpenHistory(Config{Type: TypeFile}, dir, nil)
	_ = h2.Append(time.Minute, []HistoryRow{hrow(2, "b")})
	if got, _ := h2.Read(time.Minute, time.Time{}, time.Time{}); rowsText(got) != `0={"v":"a"} 2={"v":"b"} ` {
		t.Errorf("reopened: %s", rowsText(got))
	}
	if _, err := os.Stat(filepath.Join(dir, "stats", "60", strconv.FormatInt(histBase.Unix(), 10)+".jsonl.gz")); err != nil {
		t.Errorf("segment file: %v", err)
	}
	// Other files in the folder do not count.
	_ = os.WriteFile(filepath.Join(dir, "stats", "notes.txt"), []byte("x"), 0o600)
	h3, _ := OpenHistory(Config{Type: TypeFile}, dir, nil)
	if u, err := h3.Usage(); err != nil || len(u) != 1 {
		t.Errorf("usage with a stray file: %+v %v", u, err)
	}
	// A broken segment is an error.
	_ = os.WriteFile(filepath.Join(dir, "stats", "60", strconv.FormatInt(histBase.Unix(), 10)+".jsonl.gz"), []byte("x"), 0o600)
	h4, _ := OpenHistory(Config{Type: TypeFile}, dir, nil)
	if _, err := h4.Read(time.Minute, time.Time{}, time.Time{}); err == nil {
		t.Error("broken segment: no error")
	}
}

func TestFileHistoryEncrypted(t *testing.T) {
	dir := t.TempDir()
	key := "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	h, err := OpenHistory(Config{Type: TypeFile, Encryption: Encryption{Key: key}}, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	historyContract(t, h)
	_ = h.Append(time.Minute, []HistoryRow{hrow(0, "secret")})
	if _, err := OpenHistory(Config{Type: TypeFile}, dir, nil); err != nil {
		t.Fatal(err)
	}
	plain, _ := OpenHistory(Config{Type: TypeFile}, dir, nil)
	if _, err := plain.Read(time.Minute, time.Time{}, time.Time{}); err == nil {
		t.Error("encrypted segment read without a key")
	}
}

func TestSQLiteHistory(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "c.db"), testW)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h, err := OpenHistory(Config{Type: TypeSQLite}, "", st)
	if err != nil || h != History(st) {
		t.Fatalf("sqlite history %T %v", h, err)
	}
	historyContract(t, h)
}

func TestS3History(t *testing.T) {
	backend := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	defer srv.Close()
	if err := backend.CreateBucket("osk"); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Type: TypeS3, S3: &S3Config{
		Endpoint: srv.URL, Bucket: "osk", Prefix: "p/", AccessKey: "k", SecretKey: "s", PathStyle: true, Region: "us-east-1",
	}}
	h, err := OpenHistory(cfg, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	historyContract(t, h)
}

func TestOpenHistoryMemory(t *testing.T) {
	h, err := OpenHistory(Config{}, "", nil)
	if _, ok := h.(*MemHistory); !ok || err != nil {
		t.Errorf("no data dir: %T %v", h, err)
	}
	if _, err := OpenHistory(Config{Encryption: Encryption{Key: "bad"}}, "", nil); err == nil {
		t.Error("bad key accepted")
	}
}

// In a distributed role, each process has its own stats next to the
// shared captures.
func TestInstanceHistory(t *testing.T) {
	dir := t.TempDir()
	id := Identity{Tenant: DefaultTenant, Part: Part{Ingestor: "an-1", Boot: "b1"}}
	h, err := OpenHistory(Config{Type: TypeFile, InstanceStats: true}, dir, NewFile(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Append(time.Minute, []HistoryRow{hrow(0, "a")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stats", "an-1", "60")); err != nil {
		t.Errorf("stats of the instance: %v", err)
	}
}
