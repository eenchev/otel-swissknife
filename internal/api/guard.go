package api

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/hostguard"
)

// Protect wraps the UI and API handler with the browser guards:
//   - DNS rebinding: on a loopback listener, the Host must be a loopback
//     name or an address, thus a web page on another domain that resolves
//     to 127.0.0.1 cannot read or change the proxy. With allowedHosts
//     (ui.allowed_hosts), other listeners accept only these names (and
//     addresses);
//   - cross-site requests: a browser request from another origin with a
//     method that changes data (POST, PUT, DELETE) is refused (CSRF);
//   - security headers, with a Content-Security-Policy that allows only
//     the UI's own scripts.
//
// Clients that are not browsers (curl, the MCP server) are not changed.
func Protect(next http.Handler, ui fs.FS, allowedHosts []string) http.Handler {
	cop := http.NewCrossOriginProtection()
	csp := contentPolicy(ui)
	guarded := cop.Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if !hostguard.Host(r.Host, local, allowedHosts) {
			http.Error(w, "forbidden: the Host header is not allowed (DNS rebinding protection)", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", csp)
		guarded.ServeHTTP(w, r)
	})
}

var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// contentPolicy allows scripts from the UI itself and the inline scripts
// of index.html, by their hashes.
func contentPolicy(ui fs.FS) string {
	scripts := []string{"'self'"}
	if ui != nil {
		if page, err := fs.ReadFile(ui, "index.html"); err == nil {
			for _, m := range inlineScript.FindAllSubmatch(page, -1) {
				sum := sha256.Sum256(m[1])
				scripts = append(scripts, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
			}
		}
	}
	return "default-src 'self'; script-src " + strings.Join(scripts, " ") + "; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
}
