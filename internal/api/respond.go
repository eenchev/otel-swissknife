package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/klauspost/compress/gzip"
)

// minGzip is the smallest body that the API compresses.
const minGzip = 1024

var gzipPool = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}

// writeOK writes a JSON answer to a successful call. A GET answer has an
// ETag: when the UI polls and nothing changed, it gets 304 and no body.
// A large answer is gzip-compressed when the client accepts it.
func writeOK(w http.ResponseWriter, r *http.Request, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		writeErr(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mimeJSON)
	if r.Method == http.MethodGet {
		sum := fnv.New64a()
		_, _ = sum.Write(buf.Bytes())
		tag := fmt.Sprintf(`W/"%x"`, sum.Sum64())
		h.Set("ETag", tag)
		h.Set("Cache-Control", "no-cache")
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	writeBody(w, r, buf.Bytes())
}

// writeBody writes b with status 200, compressed when that helps.
func writeBody(w http.ResponseWriter, r *http.Request, b []byte) {
	h := w.Header()
	h.Add("Vary", "Accept-Encoding")
	if len(b) < minGzip || !acceptsGzip(r) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
		return
	}
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
	w.WriteHeader(http.StatusOK)
	zw, _ := gzipPool.Get().(*gzip.Writer)
	zw.Reset(w)
	if _, err := zw.Write(b); err == nil {
		err = zw.Close()
		if err != nil {
			slog.DebugContext(r.Context(), "writing gzip response", "err", err)
		}
	}
	gzipPool.Put(zw)
}

func acceptsGzip(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
		name, q, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(name, "gzip") && strings.TrimSpace(q) != "q=0" {
			return true
		}
	}
	return false
}

// gzipFiles compresses the UI's text files (scripts, styles, the page and
// the logo) for clients that accept gzip. The other files go as they are.
type gzipFiles struct {
	http.ResponseWriter
	zw      *gzip.Writer
	decided bool
}

func (g *gzipFiles) WriteHeader(code int) {
	if !g.decided {
		g.decided = true
		ct := g.Header().Get("Content-Type")
		if code == http.StatusOK && g.Header().Get("Content-Encoding") == "" && compressible(ct) {
			g.Header().Set("Content-Encoding", "gzip")
			g.Header().Del("Content-Length")
			g.zw, _ = gzipPool.Get().(*gzip.Writer)
			g.zw.Reset(g.ResponseWriter)
		}
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipFiles) Write(b []byte) (int, error) {
	if !g.decided {
		g.WriteHeader(http.StatusOK)
	}
	if g.zw != nil {
		return g.zw.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipFiles) close() {
	if g.zw != nil {
		if err := g.zw.Close(); err != nil {
			slog.Debug("writing gzip file", "err", err)
		}
		gzipPool.Put(g.zw)
	}
}

func compressible(ct string) bool {
	for _, p := range []string{"text/", "application/javascript", "application/json", "image/svg+xml"} {
		if strings.HasPrefix(ct, p) {
			return true
		}
	}
	return false
}
