package semconv

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const remoteDef = "file_format: definition/2\nattributes: [{key: r.key, type: string}]\n" +
	"metrics: [{name: r.metric, instrument: counter}]\n"

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, text := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.WriteHeader(&tar.Header{Name: "repo-1.0/link.yaml", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink})
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

func zipFile(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, text := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(text))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestDownload(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir()) // other tests and processes download at the same time
	repo := map[string]string{
		"repo-1.0/model/r.yaml": remoteDef, "repo-1.0/README.md": "skipped", "repo-1.0/other/x.yaml": "groups: []",
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, ".zip"):
			_, _ = w.Write(zipFile(t, map[string]string{"model/r.yaml": remoteDef}))
		case strings.HasSuffix(r.URL.Path, "/evil.tar.gz"):
			_, _ = w.Write(tarGz(t, map[string]string{"../../evil.yaml": remoteDef}))
		case strings.Contains(r.URL.Path, "missing"):
			http.NotFound(w, r)
		default:
			_, _ = w.Write(tarGz(t, repo))
		}
	}))
	defer srv.Close()
	codeload = srv.URL
	t.Cleanup(func() { codeload = "https://codeload.github.com" })
	on := LoadOptions{Download: true}
	for _, ref := range []string{
		"https://github.com/acme/semconv@v1.0[model]",
		"https://github.com/acme/semconv.git[model]",
		srv.URL + "/r.zip[model]",
		srv.URL + "/r.tar.gz[model]",
	} {
		r, err := LoadWith(on, ref)
		if err != nil || r.Lookup("r.key") == nil {
			t.Errorf("%s: %v", ref, err)
		}
	}
	if paths[0] != "/acme/semconv/tar.gz/v1.0" || paths[1] != "/acme/semconv/tar.gz/HEAD" {
		t.Errorf("GitHub paths %v", paths)
	}
	for ref, want := range map[string]string{
		srv.URL + "/missing.tar.gz":             "404",
		srv.URL + "/r.tar.gz[nope]":             "no folder",
		"https://gitlab.com/acme/semconv@v1[x]": "only .zip",
	} {
		if _, err := LoadWith(on, ref); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", ref, err)
		}
	}
	// A name with .. stays inside the download directory.
	if r, err := LoadWith(on, srv.URL+"/evil.tar.gz"); err != nil || r.Lookup("r.key") == nil {
		t.Errorf("evil names: %v", err)
	}
	if _, err := Load(srv.URL + "/r.zip"); err == nil || !strings.Contains(err.Error(), "-registry-download") {
		t.Errorf("no download: %v", err)
	}
	// A manifest dependency on a remote archive, by schema_url only.
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"manifest.yaml": "dependencies: [{schema_url: \"" + srv.URL + "/dep.tar.gz\"}]\n",
		"own.yaml":      "file_format: definition/2\nattributes: [{key: own.key, type: int}]\nimports: {metrics: [r.*]}\n",
	})
	r, err := LoadWith(on, dir)
	if err != nil || r.Lookup("r.key") == nil || r.Metrics["r.metric"] == nil {
		t.Fatalf("dependency: %v", err)
	}
	entries, _ := os.ReadDir(os.TempDir())
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "otel-swissknife-registry-") {
			t.Errorf("download %s is not removed", e.Name())
		}
	}
}

func TestParseVdir(t *testing.T) {
	for in, want := range map[string]vdir{
		"https://github.com/o/r@v1.2[model]":  {source: "https://github.com/o/r", ref: "v1.2", sub: "model"},
		"https://user@host/a.zip":             {source: "https://user@host/a.zip"},
		"https://h/x.tar.gz[a/b]":             {source: "https://h/x.tar.gz", sub: "a/b"},
		"https://github.com/o/r.git@0123abcd": {source: "https://github.com/o/r.git", ref: "0123abcd"},
	} {
		if got := parseVdir(in); got != want {
			t.Errorf("%s: %+v", in, got)
		}
	}
}

// A downloaded registry is not trusted: its manifest may not name local
// folders outside the download, and its sub folder may not leave it.
func TestDownloadStaysInside(t *testing.T) {
	local := t.TempDir()
	writeFiles(t, local, map[string]string{"secret.yaml": remoteDef})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/abs.tar.gz"):
			_, _ = w.Write(tarGz(t, map[string]string{
				"top/manifest.yaml": "dependencies: [{registry_path: \"" + local + "\"}]\n",
			}))
		case strings.HasSuffix(r.URL.Path, "/rel.tar.gz"):
			_, _ = w.Write(tarGz(t, map[string]string{
				"top/manifest.yaml": "dependencies: [{registry_path: ../../../../../../../../" + local + "}]\n",
			}))
		default:
			_, _ = w.Write(tarGz(t, map[string]string{
				"top/manifest.yaml": "dependencies: [{registry_path: model}]\n",
				"top/model/r.yaml":  remoteDef,
			}))
		}
	}))
	defer srv.Close()
	on := LoadOptions{Download: true}
	for _, ref := range []string{srv.URL + "/abs.tar.gz", srv.URL + "/rel.tar.gz"} {
		if _, err := LoadWith(on, ref); err == nil || !strings.Contains(err.Error(), "local dependency") {
			t.Errorf("%s: %v", ref, err)
		}
	}
	if r, err := LoadWith(on, srv.URL+"/ok.tar.gz"); err != nil || r.Lookup("r.key") == nil {
		t.Errorf("own folder: %v", err)
	}
	for _, sub := range []string{"[../..]", "[/etc]", "[a/../../b]"} {
		if _, err := LoadWith(on, srv.URL+"/ok.tar.gz"+sub); err == nil || !strings.Contains(err.Error(), "relative path") {
			t.Errorf("sub %s: %v", sub, err)
		}
	}
}
