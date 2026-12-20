package e2e

import (
	"net/http"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
)

type settings struct {
	ResponseMode      string   `json:"response_mode"`
	ServiceAttributes []string `json:"service_attributes"`
}

// PUT /settings sets the service attributes and keeps the response mode;
// the map then shows the service from the custom attribute.
func TestServiceAttributes(t *testing.T) {
	t.Cleanup(func() { model.SetServiceAttributes(nil) })
	proxy := start(t, "primary")
	url := proxy.api.URL + "/api/v1/settings"
	if code, out := putJSON(t, url, map[string]any{"service_attributes": []string{"app.name", " "}}); code != http.StatusOK {
		t.Fatalf("put: %d %s", code, out)
	}
	var got settings
	getJSON(t, url, &got)
	if got.ResponseMode != "primary" || len(got.ServiceAttributes) != 1 || got.ServiceAttributes[0] != "app.name" {
		t.Fatalf("settings %+v", got)
	}
	if code, out := putJSON(t, url, map[string]any{"response_mode": "async"}); code != http.StatusOK {
		t.Fatalf("put mode: %d %s", code, out)
	}
	getJSON(t, url, &got)
	if got.ResponseMode != "async" || len(got.ServiceAttributes) != 1 {
		t.Fatalf("mode only %+v", got)
	}

	req := sampleTraces()
	res := req.GetResourceSpans()[0].GetResource()
	res.Attributes = append(res.Attributes, &commonpb.KeyValue{
		Key: "app.name", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "billing"}},
	})
	if _, err := exportTraces(t, proxy.grpcAddr, req); err != nil {
		t.Fatal(err)
	}
	var rep mapReport
	eventually(t, "the flow", func() bool {
		getJSON(t, proxy.api.URL+"/api/v1/map?signal=traces", &rep)
		return len(rep.Flows) == 1
	})
	if rep.Flows[0].Service != "billing" {
		t.Errorf("service %q", rep.Flows[0].Service)
	}

	if code, _ := putJSON(t, url, map[string]any{"service_attributes": []string{}}); code != http.StatusOK {
		t.Fatal("reset")
	}
	getJSON(t, url, &got)
	if got.ServiceAttributes != nil {
		t.Errorf("after reset %+v", got)
	}
}
