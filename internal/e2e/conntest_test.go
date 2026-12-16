package e2e

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/conntest"
)

func testConnection(t *testing.T, base, name string) (int, conntest.Report) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/v1/destinations/"+name+"/test", http.NoBody)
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
	n := start(t, "async", grpcDest("b", backend.grpcAddr))
	code, r := testConnection(t, n.api.URL, "b")
	if code != http.StatusOK || !r.OK || len(r.Steps) != 3 || r.Steps[2].Name != "otlp" {
		t.Errorf("report %d %+v", code, r)
	}
	if code, _ := testConnection(t, n.api.URL, "unknown"); code != http.StatusNotFound {
		t.Errorf("unknown destination: %d", code)
	}
}
