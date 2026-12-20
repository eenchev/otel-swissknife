package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWriteOKETagAndGzip(t *testing.T) {
	big := map[string]string{"text": strings.Repeat("a", 2*minGzip)}
	get := func(hdr map[string]string, method string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1/x", http.NoBody)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		writeOK(w, r, big)
		return w
	}
	first := get(nil, http.MethodGet)
	tag := first.Header().Get("ETag")
	if first.Code != 200 || tag == "" || first.Header().Get("Content-Encoding") != "" {
		t.Fatalf("first: %d %q", first.Code, tag)
	}
	if again := get(map[string]string{"If-None-Match": tag}, http.MethodGet); again.Code != http.StatusNotModified ||
		again.Body.Len() != 0 {
		t.Errorf("unchanged: %d, %d bytes", again.Code, again.Body.Len())
	}
	if post := get(map[string]string{"If-None-Match": tag}, http.MethodPost); post.Code != 200 ||
		post.Header().Get("ETag") != "" {
		t.Errorf("POST: %d", post.Code)
	}
	zipped := get(map[string]string{"Accept-Encoding": "br, gzip"}, http.MethodGet)
	if zipped.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("not compressed")
	}
	zr, err := gzip.NewReader(zipped.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); !strings.Contains(string(b), strings.Repeat("a", 100)) {
		t.Error("bad gzip body")
	}
	if get(map[string]string{"Accept-Encoding": "gzip;q=0"}, http.MethodGet).Header().Get("Content-Encoding") != "" {
		t.Error("gzip;q=0 compressed")
	}
	small := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	r.Header.Set("Accept-Encoding", "gzip")
	writeOK(small, r, map[string]int{"n": 1})
	if small.Header().Get("Content-Encoding") != "" {
		t.Error("small answer compressed")
	}
	bad := httptest.NewRecorder()
	writeOK(bad, httptest.NewRequest(http.MethodGet, "/", http.NoBody), func() {})
	if bad.Code != http.StatusInternalServerError {
		t.Errorf("unencodable: %d", bad.Code)
	}
}

func TestSPACachingAndGzip(t *testing.T) {
	files := fstest.MapFS{
		"index.html":       {Data: []byte("<html>" + strings.Repeat("x", 2000))},
		"assets/app-1.js":  {Data: []byte(strings.Repeat("let a=1;", 300))},
		"assets/font.woff": {Data: []byte("binary")},
	}
	h := spa(files)
	get := func(path string, gz bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		if gz {
			r.Header.Set("Accept-Encoding", "gzip")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	js := get("/assets/app-1.js", true)
	if js.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		js.Header().Get("Content-Encoding") != "gzip" || js.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("asset headers %v", js.Header())
	}
	zr, err := gzip.NewReader(js.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); len(b) != 2400 {
		t.Errorf("unzipped %d bytes", len(b))
	}
	if page := get("/", true); page.Header().Get("Cache-Control") != "no-cache" ||
		page.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("page headers %v", page.Header())
	}
	if font := get("/assets/font.woff", true); font.Header().Get("Content-Encoding") != "" || font.Body.String() != "binary" {
		t.Errorf("font %v", font.Header())
	}
	if plain := get("/assets/app-1.js", false); plain.Header().Get("Content-Encoding") != "" || plain.Body.Len() != 2400 {
		t.Error("no gzip asked")
	}
	if missing := get("/nope.js", true); missing.Code != http.StatusNotFound || missing.Header().Get("Content-Encoding") != "" {
		t.Errorf("missing: %d %v", missing.Code, missing.Header())
	}
}
