package e2e

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func exportMetrics(t *testing.T, addr string, req *colmetricspb.ExportMetricsServiceRequest) {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := colmetricspb.NewMetricsServiceClient(conn).Export(ctx, req); err != nil {
		t.Fatal(err)
	}
}

func TestCardinalityAPI(t *testing.T) {
	proxy := start(t, "async")
	exportMetrics(t, proxy.grpcAddr, testutil.Gauge("api", "http/requests", 7))
	base := proxy.api.URL + "/api/v1/cardinality"
	var ov cardinality.Overview
	eventually(t, "cardinality", func() bool {
		getJSON(t, base, &ov)
		// The request is inspected item by item, so wait for all of it.
		return len(ov.Metrics) == 1 && ov.Metrics[0].Points == 7
	})
	if ov.Metrics[0].Series != 7 {
		t.Errorf("overview %+v", ov.Metrics)
	}
	var d cardinality.Detail
	getJSON(t, base+"/metric?name="+url.QueryEscape("http/requests"), &d)
	if len(d.Keys) == 0 || d.Keys[0].Key != "idx" || d.Keys[0].Distinct != 7 {
		t.Errorf("detail %+v", d)
	}
	res, err := http.Get(base + "/metric?name=nope")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown metric: %d", res.StatusCode)
	}
	if code, _ := deleteReq(t, base); code != http.StatusOK {
		t.Errorf("reset %d", code)
	}
}
