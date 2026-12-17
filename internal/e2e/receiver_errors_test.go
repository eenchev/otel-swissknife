package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// The OTLP/HTTP receiver answers a wrong method with 405 and an Allow
// header, whatever the content type, and a wrong content type with 415.
func TestHTTPReceiverErrors(t *testing.T) {
	proxy := start(t, "async")
	base := "http://" + proxy.httpAddr
	for _, tc := range []struct {
		method, path, ctype string
		want                int
	}{
		{http.MethodGet, "/v1/traces", "", http.StatusMethodNotAllowed},
		{http.MethodPut, "/v1/logs", "application/json", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/v2/spans", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/v1/traces", "text/plain", http.StatusUnsupportedMediaType},
		{http.MethodPost, "/v1/traces", "application/json", http.StatusOK},
	} {
		req, err := http.NewRequest(tc.method, base+tc.path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		if tc.ctype != "" {
			req.Header.Set("Content-Type", tc.ctype)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != tc.want {
			t.Errorf("%s %s (%q): %d, want %d", tc.method, tc.path, tc.ctype, res.StatusCode, tc.want)
		}
		if tc.want == http.StatusMethodNotAllowed && res.Header.Get("Allow") != http.MethodPost {
			t.Errorf("%s %s: Allow %q", tc.method, tc.path, res.Header.Get("Allow"))
		}
	}
}
