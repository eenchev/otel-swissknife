// Package hostguard protects HTTP listeners against DNS rebinding. In a
// DNS rebinding attack, a web page on the attacker's domain makes its
// name resolve to the address of a local service. The browser then sends
// the page's requests to the service, as same-origin requests, with the
// attacker's name in the Host header. A check of the Host header stops
// this.
package hostguard

import (
	"net"
	"net/http"
	"strings"
)

// Host reports whether a request with this Host header can come to a
// listener on local (the listener's address). allowed is an optional list
// of host names ("example.com", or "*.example.com" for the subdomains).
//
//   - A loopback name or address ("localhost", "*.localhost", 127.0.0.1,
//     ::1) is always allowed.
//   - On a loopback listener, all other hosts are refused.
//   - On other listeners, an IP address is allowed: DNS rebinding needs a
//     name. Other names are refused only when allowed is set and has no
//     match.
func Host(host string, local net.Addr, allowed []string) bool {
	h := strip(host)
	if Loopback(h) {
		return true
	}
	if local != nil && Loopback(local.String()) {
		return false
	}
	if net.ParseIP(h) != nil || len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		a = strings.ToLower(a)
		if a == h || (strings.HasPrefix(a, "*.") && strings.HasSuffix(h, a[1:])) {
			return true
		}
	}
	return false
}

// Wrap refuses with 403 the requests whose Host header Host refuses.
func Wrap(next http.Handler, allowed []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if !Host(r.Host, local, allowed) {
			http.Error(w, "forbidden: the Host header is not allowed (DNS rebinding protection)", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Loopback reports whether hostport ("host", "host:port" or "[::1]:port")
// names the loopback interface: a loopback IP address, "localhost" or a
// name below ".localhost".
func Loopback(hostport string) bool {
	h := strip(hostport)
	if loopbackName(h) {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func loopbackName(h string) bool { return h == "localhost" || strings.HasSuffix(h, ".localhost") }

// strip removes the port, the IPv6 brackets, a final dot and the case.
func strip(hostport string) string {
	h := hostport
	if x, _, err := net.SplitHostPort(hostport); err == nil {
		h = x
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
}
