package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func v(s string) version {
	out, ok := parseVersion(s)
	if !ok {
		panic(s)
	}
	return out
}

func strs(vs []version) string {
	out := make([]string, len(vs))
	for i, x := range vs {
		out[i] = x.String()
	}
	return strings.Join(out, " ")
}

func TestParseVersion(t *testing.T) {
	for in, ok := range map[string]bool{
		"v0.167.0": true, "0.163.2": true, "1.2.3": true,
		"v0.168.0-nightly.202612200209": false, "v0.1": false, "x": false, "v01.2.3": false,
	} {
		if _, got := parseVersion(in); got != ok {
			t.Errorf("parseVersion(%q) = %v", in, got)
		}
	}
}

const lsRemote = `aaa	refs/tags/v0.163.0
bbb	refs/tags/v0.163.2
ccc	refs/tags/v0.164.0
ddd	refs/tags/v0.165.0-nightly.202612060211
eee	refs/tags/v0.165.0
fff	refs/tags/cmd/builder/v0.165.0
`

func TestParseTags(t *testing.T) {
	if got := strs(parseTags(lsRemote)); got != "0.163.0 0.163.2 0.164.0 0.165.0" {
		t.Errorf("tags: %s", got)
	}
}

// tags gives the minor releases from-to (patch 0) plus extra ones.
func tags(from, to int, extra ...string) []version {
	var out []version
	for m := from; m <= to; m++ {
		out = append(out, version{0, m, 0})
	}
	for _, e := range extra {
		out = append(out, v(e))
	}
	return out
}

func noArchive(missing ...string) func(version) (bool, error) {
	return func(x version) (bool, error) { return !slices.Contains(missing, x.String()), nil }
}

func TestWindow(t *testing.T) {
	all := tags(150, 168, "0.163.1", "0.163.2", "0.167.1")
	// 0.163.0 and 0.163.1 have no archives, 0.168.0 has none yet.
	win, err := window(all, version{}, noArchive("0.163.0", "0.163.1", "0.168.0"))
	if err != nil {
		t.Fatal(err)
	}
	want := "0.157.0 0.158.0 0.159.0 0.160.0 0.161.0 0.162.0 0.163.2 0.164.0 0.165.0 0.166.0 0.167.1"
	if got := strs(win); got != want {
		t.Errorf("window:\n got %s\nwant %s", got, want)
	}
	win, _ = window(all, v("0.160.0"), noArchive())
	if got := strs(win); got != "0.150.0 0.151.0 0.152.0 0.153.0 0.154.0 0.155.0 0.156.0 0.157.0 0.158.0 0.159.0 0.160.0" {
		t.Errorf("window up to 0.160.0: %s", got)
	}
	if _, err := window(all, version{}, func(version) (bool, error) { return false, errors.New("down") }); err == nil {
		t.Error("no error when the archive check fails")
	}
}

func TestConformance(t *testing.T) {
	win, _ := window(tags(157, 167), version{}, noArchive())
	if got := strs(conformance(win)); got != "0.167.0 0.162.0 0.157.0" {
		t.Errorf("conformance: %s", got)
	}
	if got := strs(conformance(win[8:])); got != "0.167.0" {
		t.Errorf("conformance of a short window: %s", got)
	}
}

type fixture struct {
	dir, versions, catalog string
}

func newFixture(t *testing.T, catalog string) fixture {
	t.Helper()
	dir := t.TempDir()
	f := fixture{dir, filepath.Join(dir, "versions.txt"), filepath.Join(dir, "otelcol.json")}
	if err := os.WriteFile(f.versions, []byte("# head\n0.167.0 sum167\n0.162.0 sum162\n0.157.0 sum157\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.catalog, []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fixture) read(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.versions)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fakeDeps(ts []version, missing ...string) deps {
	var out strings.Builder
	for _, x := range ts {
		out.WriteString("x\trefs/tags/v" + x.String() + "\n")
	}
	return deps{
		tags:       func() (string, error) { return out.String(), nil },
		hasArchive: noArchive(missing...),
		sum:        func(x version) (string, error) { return "new" + x.String(), nil },
	}
}

const catalog167 = `{"versions": ["0.157.0","0.158.0","0.159.0","0.160.0","0.161.0","0.162.0","0.163.0","0.164.0","0.165.0","0.166.0","0.167.0"]}`

func TestRunCurrent(t *testing.T) {
	f := newFixture(t, catalog167)
	win, err := run(f.versions, f.catalog, "", fakeDeps(tags(150, 168), "0.168.0"))
	if err != nil || win != "" {
		t.Fatalf("run: %q %v", win, err)
	}
	if got := f.read(t); got != "# head\n0.167.0 sum167\n0.162.0 sum162\n0.157.0 sum157\n" {
		t.Errorf("versions file changed:\n%s", got)
	}
}

func TestRunNewRelease(t *testing.T) {
	f := newFixture(t, catalog167)
	win, err := run(f.versions, f.catalog, "", fakeDeps(tags(150, 168)))
	if err != nil {
		t.Fatal(err)
	}
	if win != "0.158.0 0.159.0 0.160.0 0.161.0 0.162.0 0.163.0 0.164.0 0.165.0 0.166.0 0.167.0 0.168.0" {
		t.Errorf("window: %s", win)
	}
	if got := f.read(t); got != "# head\n0.168.0 new0.168.0\n0.163.0 new0.163.0\n0.158.0 new0.158.0\n" {
		t.Errorf("versions file:\n%s", got)
	}
}

func TestRunErrors(t *testing.T) {
	f := newFixture(t, catalog167)
	d := fakeDeps(tags(150, 168))
	if _, err := run(f.versions, f.catalog, "bad", d); err == nil {
		t.Error("no error for a bad -newest")
	}
	if _, err := run(f.versions, f.catalog, "", fakeDeps(tags(150, 166))); err == nil {
		t.Error("no error when the newest release is older than the catalog")
	}
	if win, err := run(f.versions, f.catalog, "0.166.0", d); err != nil || !strings.HasSuffix(win, "0.166.0") {
		t.Errorf("-newest older than the catalog: %q %v", win, err)
	}
	if _, err := run(f.versions, f.catalog, "", fakeDeps(tags(168, 168))); err == nil {
		t.Error("no error for a window of one release")
	}
	bad := d
	bad.tags = func() (string, error) { return "", errors.New("offline") }
	if _, err := run(f.versions, f.catalog, "", bad); err == nil {
		t.Error("no error when git fails")
	}
	bad = d
	bad.sum = func(version) (string, error) { return "", errors.New("404") }
	if _, err := run(f.versions, f.catalog, "", bad); err == nil {
		t.Error("no error when a download fails")
	}
	if _, err := run(f.versions, filepath.Join(f.dir, "none.json"), "", d); err == nil {
		t.Error("no error for a missing catalog")
	}
	if _, err := run(filepath.Join(f.dir, "none.txt"), f.catalog, "", d); err == nil {
		t.Error("no error for a missing versions file")
	}
}

func TestArchiveHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "0.1.0"):
			_, _ = w.Write([]byte("abc"))
		case strings.Contains(r.URL.Path, "0.2.0"):
			http.NotFound(w, r)
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	old := downloadBase
	downloadBase = srv.URL
	defer func() { downloadBase = old }()

	if ok, err := hasArchive(v("0.1.0")); !ok || err != nil {
		t.Errorf("0.1.0: %v %v", ok, err)
	}
	if ok, err := hasArchive(v("0.2.0")); ok || err != nil {
		t.Errorf("0.2.0: %v %v", ok, err)
	}
	if _, err := hasArchive(v("0.3.0")); err == nil {
		t.Error("no error for status 502")
	}
	// sha256("abc")
	if s, err := archiveSHA(v("0.1.0")); err != nil || s != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("sha: %s %v", s, err)
	}
	if _, err := archiveSHA(v("0.2.0")); err == nil {
		t.Error("no error for a missing archive")
	}
	downloadBase = "http://127.0.0.1:1"
	if _, err := hasArchive(v("0.1.0")); err == nil {
		t.Error("no error when the server is down")
	}
	if _, err := archiveSHA(v("0.1.0")); err == nil {
		t.Error("no error when the server is down")
	}
}
