package caller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWrap(t *testing.T) {
	for _, c := range [][2]string{
		{"", ""},
		{"basic:ann", "basic:ann"},
		{" a\nb\x7f ", "a%0Ab%7F"},
		{"oauth:Zoë", "oauth:Zo%C3%AB"},
		{strings.Repeat("\n", 300), strings.Repeat("%0A", 300)[:200]},
	} {
		in, want := c[0], c[1]
		got := "none"
		h := Wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = Of(r.Context()) }))
		r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		r.Header[Header] = []string{in}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
