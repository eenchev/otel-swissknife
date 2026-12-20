package e2e

import (
	"net/http"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestChecksAPI(t *testing.T) {
	proxy := start(t, "async")
	req := sampleTraces()
	sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
	sp.Attributes = append(sp.Attributes, testutil.Str("http.status_code", "500"))
	if _, err := exportTraces(t, proxy.grpcAddr, req); err != nil {
		t.Fatal(err)
	}
	url := proxy.api.URL + "/api/v1/checks?signal=traces"
	var rep checks.Report
	eventually(t, "checks", func() bool {
		getJSON(t, url, &rep)
		return rep.Checked == 2
	})
	if len(rep.Issues) != 1 || rep.Issues[0].Rule != checks.Deprecated || rep.Issues[0].Subject != "http.status_code" {
		t.Errorf("issues %+v", rep.Issues)
	}
	if code, _ := deleteReq(t, url); code != http.StatusOK {
		t.Fatalf("reset: %d", code)
	}
	getJSON(t, url, &rep)
	if len(rep.Issues) != 0 {
		t.Errorf("after reset %+v", rep.Issues)
	}
}
