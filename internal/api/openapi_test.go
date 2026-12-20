package api

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write api/openapi.json")

const specFile = "../../api/openapi.json"

// TestOpenAPIUpToDate fails when api/openapi.json is not the document
// that the code makes. Run "make openapi" to write it again.
func TestOpenAPIUpToDate(t *testing.T) {
	doc, err := OpenAPI("dev")
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(specFile, doc, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	committed, err := os.ReadFile(specFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, doc) {
		t.Fatal("api/openapi.json is out of date: run make openapi and commit the file")
	}
}

func TestOpenAPIDocument(t *testing.T) {
	doc, err := OpenAPI("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		OpenAPI string `json:"openapi"`
		Info    struct {
			Version string `json:"version"`
		} `json:"info"`
		Paths      map[string]map[string]map[string]any `json:"paths"`
		Servers    []map[string]string                  `json:"servers"`
		Security   []map[string]any                     `json:"security"`
		Components struct {
			Schemas         map[string]any `json:"schemas"`
			SecuritySchemes map[string]any `json:"securitySchemes"`
		} `json:"components"`
	}
	if err := json.Unmarshal(doc, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.OpenAPI != "3.1.0" || spec.Info.Version != "1.2.3" {
		t.Errorf("header: %s %s", spec.OpenAPI, spec.Info.Version)
	}
	// Auth is optional: no auth, basic auth or the session cookie.
	if len(spec.Servers) != 1 || len(spec.Security) != 3 || spec.Components.SecuritySchemes["basicAuth"] == nil ||
		spec.Components.SecuritySchemes["session"] == nil {
		t.Errorf("servers %v, security %v, schemes %v", spec.Servers, spec.Security, spec.Components.SecuritySchemes)
	}
	s := &Server{MetricsPath: "/metrics"}
	s.Handler()
	ids := map[string]bool{}
	for _, e := range s.endpoints {
		method, path, _ := strings.Cut(e.pattern, " ")
		op, found := spec.Paths[path][strings.ToLower(method)]
		if !found {
			t.Errorf("%s is not in the document", e.pattern)
			continue
		}
		if e.summary == "" {
			t.Errorf("%s has no summary", e.pattern)
		}
		id, _ := op["operationId"].(string)
		if ids[id] {
			t.Errorf("operationId %s is used two times", id)
		}
		ids[id] = true
	}
	for _, name := range []string{"capture.Info", "capture.Record", "forwarder.Status", "config.Destination"} {
		if spec.Components.Schemas[name] == nil {
			t.Errorf("no schema %s", name)
		}
	}
	// Every reference names a schema of the document.
	for _, m := range regexp.MustCompile(`"#/components/schemas/([^"]+)"`).FindAllSubmatch(doc, -1) {
		if spec.Components.Schemas[string(m[1])] == nil {
			t.Errorf("no schema for the reference %s", m[1])
		}
	}
	item := spec.Paths["/api/v1/captures/{id}/items/{seq}"]["get"]
	if !strings.Contains(string(mustJSON(t, item)), "#/components/schemas/capture.Record") {
		t.Errorf("item answer: %s", mustJSON(t, item))
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
