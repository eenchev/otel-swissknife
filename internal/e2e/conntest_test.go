package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/conntest"
)

func testConnection(t *testing.T, base, body string) (int, conntest.Report) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/v1/destinations/test", strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var r conntest.Report
	_ = json.NewDecoder(res.Body).Decode(&r)
	return res.StatusCode, r
}

// The tester reaches another proxy's OTLP/gRPC receiver: every step passes.
func TestConnectionTest(t *testing.T) {
	backend := start(t, "async")
	n := start(t, "async")
	code, r := testConnection(t, n.api.URL, `{"name":"b","endpoint":"`+backend.grpcAddr+`","tls":{"insecure":true}}`)
	if code != http.StatusOK || !r.OK || len(r.Steps) != 3 || r.Steps[2].Name != "otlp" {
		t.Errorf("report %d %+v", code, r)
	}
	if code, _ := testConnection(t, n.api.URL, `{"name":"b","protocol":"smoke"}`); code != http.StatusBadRequest {
		t.Errorf("invalid config: %d", code)
	}
}
