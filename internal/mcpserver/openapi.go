package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The OpenAPI document of the proxy's REST API, as a resource (the whole
// document) and as a tool (one part of it, so that the answer stays small).

const (
	apiSchemaPath = "/openapi.json"
	argPath       = "path"
	argSchema     = "schema"
)

var apiSchemaResource = &mcp.Resource{
	URI: "otel-swissknife://api/openapi.json", Name: "openapi", Title: "OpenAPI schema of the proxy API",
	MIMEType:    "application/json",
	Description: "The OpenAPI 3.1 document of the otel-swissknife REST API (/api/v1), from the proxy.",
}

var apiSchemaTool = tool{
	name: "get_api_schema", title: "API schema", method: http.MethodGet, path: apiSchemaPath,
	desc: "Read the OpenAPI schema of the proxy's REST API. With no arguments: the paths with their " +
		"operations and summaries, and the names of the schemas. With path: the operations of that path " +
		"(for example /api/v1/captures). With schema: that schema (for example capture.Record). " +
		"The full document is the resource otel-swissknife://api/openapi.json.",
	params: []param{
		{name: argPath, typ: tString, in: inLocal, desc: "A path of the document, for example /api/v1/captures."},
		{name: argSchema, typ: tString, in: inLocal, desc: "A schema name, for example capture.Record."},
	},
	pick: pickAPISchema,
}

type openAPIDoc struct {
	Info  json.RawMessage                       `json:"info"`
	Paths map[string]map[string]json.RawMessage `json:"paths"`
	// Components holds the schemas by name.
	Components struct {
		Schemas map[string]json.RawMessage `json:"schemas"`
	} `json:"components"`
}

type apiSchemaIndex struct {
	Info    json.RawMessage       `json:"info"`
	Paths   map[string][]opResume `json:"paths"`
	Schemas []string              `json:"schemas"`
	Hint    string                `json:"hint"`
}

type opResume struct {
	Method  string `json:"method"`
	Summary string `json:"summary"`
}

func pickAPISchema(raw json.RawMessage, args map[string]any) (json.RawMessage, error) {
	var doc openAPIDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("the proxy answered no OpenAPI document: %w", err)
	}
	if p, _ := args[argPath].(string); p != "" {
		ops, ok := doc.Paths[p]
		if !ok {
			return nil, fmt.Errorf("the path %s is not in the API schema", p)
		}
		return json.Marshal(ops)
	}
	if name, _ := args[argSchema].(string); name != "" {
		sch, ok := doc.Components.Schemas[name]
		if !ok {
			return nil, fmt.Errorf("the schema %s is not in the API schema", name)
		}
		return sch, nil
	}
	idx := apiSchemaIndex{
		Info: doc.Info, Paths: map[string][]opResume{}, Schemas: []string{},
		Hint: "Give path or schema for details. A $ref #/components/schemas/X is the schema X.",
	}
	for path, ops := range doc.Paths {
		for method, raw := range ops {
			var op struct {
				Summary string `json:"summary"`
			}
			_ = json.Unmarshal(raw, &op)
			idx.Paths[path] = append(idx.Paths[path], opResume{Method: method, Summary: op.Summary})
		}
		slices.SortFunc(idx.Paths[path], func(a, b opResume) int { return strings.Compare(a.Method, b.Method) })
	}
	for name := range doc.Components.Schemas {
		idx.Schemas = append(idx.Schemas, name)
	}
	slices.Sort(idx.Schemas)
	return json.Marshal(idx)
}

func (s *Server) readAPISchema(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	ctx = withTrace(ctx, req.Params.GetMeta())
	t0 := time.Now()
	out, err := s.api.do(ctx, http.MethodGet, apiSchemaPath, nil)
	s.metrics.observe("resource:openapi", err, time.Since(t0))
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
		URI: req.Params.URI, MIMEType: "application/json", Text: string(out),
	}}}, nil
}
