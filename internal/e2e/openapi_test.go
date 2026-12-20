package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// TestAnswersMatchOpenAPI checks real answers of the API, with traffic,
// against the schemas of the OpenAPI document.
func TestAnswersMatchOpenAPI(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("grpc-backend", backend.grpcAddr))
	if _, err := proxy.p.Captures.Create(capture.Definition{ID: "all", Signal: model.Traces}); err != nil {
		t.Fatal(err)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces(), "authorization", "Bearer x"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "captured items", func() bool {
		s, err := proxy.p.Captures.Session("all")
		return err == nil && s.Info().Buffered == 2
	})
	schemas := openAPISchemas(t)
	base := proxy.api.URL + "/api/v1"
	for path, schema := range map[string]string{
		"/stats/overview":       "api.overviewAnswer",
		"/stats/traces":         "stats.Detail",
		"/requests/traces":      "api.requestsAnswer",
		"/captures":             "api.capturesAnswer",
		"/captures/all/items":   "capture.Page",
		"/destinations":         "api.destinationsAnswer",
		"/receivers":            "api.receiversAnswer",
		"/processors":           "api.processorsAnswer",
		"/sampling":             "api.samplingBody",
		"/limits":               "config.Limits",
		"/checks?signal=traces": "checks.Report",
		"/map":                  "api.pipelineMap",
		"/meta/traces":          "api.metaAnswer",
		"/cardinality":          "cardinality.Overview",
		"/clockskew":            "clockskew.Report",
		"/duplicates":           "duplicates.Report",
		"/pii?signal=traces":    "pii.Report",
		"/compose/results":      "api.resultsAnswer",
	} {
		var v any
		getJSON(t, base+path, &v)
		if err := schemas(schema).Validate(v); err != nil {
			t.Errorf("GET %s does not match %s: %v", path, schema, err)
		}
	}
	var page struct {
		Items []struct {
			Seq uint64 `json:"seq"`
		} `json:"items"`
	}
	getJSON(t, base+"/captures/all/items", &page)
	if len(page.Items) == 0 {
		t.Fatal("no items")
	}
	var item any
	getJSON(t, fmt.Sprintf("%s/captures/all/items/%d", base, page.Items[0].Seq), &item)
	if err := schemas("capture.Record").Validate(item); err != nil {
		t.Errorf("an item does not match capture.Record: %v", err)
	}
	var served struct {
		OpenAPI string `json:"openapi"`
	}
	getJSON(t, base+"/openapi.json", &served)
	if served.OpenAPI != "3.1.0" {
		t.Errorf("served document: %+v", served)
	}
}

// openAPISchemas reads the document that the proxy serves and returns a
// function that gives the resolved schema of a component.
func openAPISchemas(t *testing.T) func(name string) *jsonschema.Resolved {
	t.Helper()
	doc, err := api.OpenAPI("test")
	if err != nil {
		t.Fatal(err)
	}
	// JSON Schema resolves "#/$defs/x" itself; the document uses
	// "#/components/schemas/x".
	text := strings.ReplaceAll(string(doc), "#/components/schemas/", "#/$defs/")
	var spec struct {
		Components struct {
			Schemas map[string]*jsonschema.Schema `json:"schemas"`
		} `json:"components"`
	}
	if err := json.NewDecoder(io.LimitReader(strings.NewReader(text), 1<<24)).Decode(&spec); err != nil {
		t.Fatal(err)
	}
	return func(name string) *jsonschema.Resolved {
		root := &jsonschema.Schema{
			Schema: "https://json-schema.org/draft/2020-12/schema",
			Ref:    "#/$defs/" + name, Defs: spec.Components.Schemas,
		}
		rs, err := root.Resolve(nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return rs
	}
}
