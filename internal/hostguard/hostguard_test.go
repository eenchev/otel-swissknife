package hostguard

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

var (
	loop   = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	public = &net.TCPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 8080}
)

func TestHost(t *testing.T) {
	cases := []struct {
		host    string
		local   net.Addr
		allowed []string
		want    bool
	}{
		{"localhost:8080", loop, nil, true},
		{"LOCALHOST.:8080", loop, nil, true},
		{"app.localhost", loop, nil, true},
		{"127.0.0.1:8080", loop, nil, true},
		{"[::1]:8080", loop, nil, true},
		{"evil.example:8080", loop, nil, false},
		{"10.0.0.1:8080", loop, nil, false},
		{"evil.example", public, nil, true},
		{"10.0.0.5:8080", public, []string{"osk.example.com"}, true},
		{"osk.example.com", public, []string{"osk.example.com"}, true},
		{"a.osk.example.com:443", public, []string{"*.osk.example.com"}, true},
		{"evil.example", public, []string{"osk.example.com", "*.osk.example.com"}, false},
		{"evil.example", nil, nil, true},
	}
	for _, c := range cases {
		if got := Host(c.host, c.local, c.allowed); got != c.want {
			t.Errorf("Host(%q, %v, %v) = %v, want %v", c.host, c.local, c.allowed, got, c.want)
		}
	}
}

func TestLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:1": true, "[::1]:1": true, "localhost:1": true, "Localhost": true, "x.localhost:1": true,
		"[::ffff:127.0.0.1]:1": true, "0.0.0.0:1": false, "[::]:1": false, ":4318": false, "localhost.example:1": false,
	} {
		if Loopback(addr) != want {
			t.Errorf("Loopback(%q) != %v", addr, want)
		}
	}
}

func TestWrap(t *testing.T) {
	h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }), nil)
	for host, want := range map[string]int{"localhost:8080": http.StatusOK, "evil.example": http.StatusForbidden} {
		r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		r.Host = host
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, loop))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("%s: %d", host, rec.Code)
		}
	}
}
