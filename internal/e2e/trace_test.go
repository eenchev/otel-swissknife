package e2e

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func postProto(t *testing.T, url string, m proto.Message) {
	t.Helper()
	b, _ := proto.Marshal(m)
	res, err := http.Post(url, "application/x-protobuf", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST %s: %d", url, res.StatusCode)
	}
}

// A trace's spans, its logs and the data points whose exemplars point to
// it come back together, from the live tails of all three signals.
func TestTraceAcrossSignals(t *testing.T) {
	proxy := start(t, "async")
	traceID := bytes.Repeat([]byte{1}, 16)
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	logs := testutil.Logs("checkout", logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "payment failed", "unrelated")
	logs.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()[0].TraceId = traceID
	postProto(t, "http://"+proxy.httpAddr+"/v1/logs", logs)
	metrics := testutil.Gauge("checkout", "pay.latency", 2)
	dp := metrics.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetGauge().GetDataPoints()[0]
	dp.Exemplars = []*metricspb.Exemplar{{TraceId: traceID, Value: &metricspb.Exemplar_AsDouble{AsDouble: 3}}}
	exportMetrics(t, proxy.grpcAddr, metrics)

	var got struct {
		Items []capture.Record `json:"items"`
	}
	url := proxy.api.URL + "/api/v1/traces/" + strings.ToUpper(strings.Repeat("01", 16))
	eventually(t, "trace items", func() bool {
		getJSON(t, url, &got)
		return len(got.Items) == 4
	})
	signals := map[string]int{}
	for _, r := range got.Items {
		signals[string(r.Signal)]++
	}
	if signals["traces"] != 2 || signals["logs"] != 1 || signals["metrics"] != 1 {
		t.Errorf("items by signal %v", signals)
	}
}
