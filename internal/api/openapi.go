package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
)

// endpoint is one JSON API route: its handler and what the OpenAPI
// document says about it. The answer type comes from the handler itself,
// thus the document cannot drift from the code.
type endpoint struct {
	summary string
	query   []string
	body    reflect.Type
	answer  reflect.Type
	fn      func(*http.Request) (any, error)
}

// do makes an endpoint from a handler with a concrete answer type.
func do[A any](summary string, fn func(*http.Request) (A, error)) endpoint {
	return endpoint{
		summary: summary, answer: reflect.TypeFor[A](),
		fn: func(r *http.Request) (any, error) { return fn(r) },
	}
}

// withBody names the JSON request body type of e.
func withBody[B any](e endpoint) endpoint {
	e.body = reflect.TypeFor[B]()
	return e
}

// withQuery names the query parameters of e.
func (e endpoint) withQuery(names ...string) endpoint {
	e.query = names
	return e
}

// rawRoute is a route that does not answer JSON: a download, a probe or
// the metrics.
type rawRoute struct {
	pattern, summary, contentType string
	query                         []string
}

// okAnswer is the answer of an action with no other result.
type okAnswer struct {
	OK bool `json:"ok"`
}

var okResult = okAnswer{OK: true}

// OpenAPI returns the OpenAPI 3.1 document of the API, as indented JSON.
// The document does not depend on the configuration: the metrics and the
// reload paths are shown with their defaults.
func OpenAPI(version string) ([]byte, error) {
	s := &Server{MetricsPath: "/metrics", ReloadEndpoint: &config.ReloadEndpoint{Path: "/-/reload", Method: "POST"}}
	s.Handler()
	var roots []reflect.Type
	for _, e := range s.endpoints {
		roots = append(roots, e.answer)
		if e.body != nil {
			roots = append(roots, e.body)
		}
	}
	b, err := newSpecBuilder(roots)
	if err != nil {
		return nil, err
	}
	for _, e := range s.endpoints {
		if err := b.addEndpoint(e.pattern, e.endpoint); err != nil {
			return nil, fmt.Errorf("%s: %w", e.pattern, err)
		}
	}
	for _, r := range s.raw {
		b.addRaw(r)
	}
	doc := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "OTEL SwissKnife API",
			"version":     version,
			"description": "The REST API of the OTEL SwissKnife UI. Errors have the form {\"error\": \"...\"}.",
			"license":     map[string]any{keyName: "Apache License 2.0", "identifier": "Apache-2.0"},
		},
		"servers": []any{map[string]any{"url": "/", "description": "The UI address of the proxy (ui.listen)"}},
		// ui.auth is optional (docs/ui-auth.md): no auth, basic auth, or the
		// session cookie of a basic or OpenID Connect sign-in.
		"security": []any{map[string]any{}, map[string]any{"basicAuth": []any{}}, map[string]any{"session": []any{}}},
		"paths":    b.paths,
		"components": map[string]any{
			"schemas": b.schemas,
			"securitySchemes": map[string]any{
				"basicAuth": map[string]any{"type": "http", "scheme": "basic"},
				"session":   map[string]any{"type": "apiKey", "in": "cookie", "name": "osk_session"},
			},
		},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

type specBuilder struct {
	paths   map[string]map[string]any
	schemas map[string]*jsonschema.Schema
	opts    *jsonschema.ForOptions
}

// shownAs are types whose JSON is not their Go fields: the schema is made
// from the second type.
var shownAs = map[reflect.Type]reflect.Type{
	reflect.TypeFor[flow.Request]():   reflect.TypeFor[flow.RequestView](),
	reflect.TypeFor[capture.Record](): reflect.TypeFor[recordView](),
}

// recordView is a captured item as the API shows it: its fields and the
// request that brought it.
type recordView struct {
	recordFields
	// StoredBy is the process that stored the item: with the capture id
	// and seq, it makes the item unique across instances.
	StoredBy *capture.StoredBy `json:"stored_by,omitempty"`
	Resource map[string]any    `json:"resource"`
	Scope    map[string]any    `json:"scope"`
	Item     map[string]any    `json:"item"`
	Request  *flow.Request     `json:"request,omitempty"`
}

type recordFields capture.Record

// newSpecBuilder makes one component schema for each named struct type
// that the roots use. The other schemas refer to them.
func newSpecBuilder(roots []reflect.Type) (*specBuilder, error) {
	base := map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[config.Duration](): {Type: typeString, Description: "a duration, for example 10s or 5m"},
		reflect.TypeFor[config.ByteSize](): {Type: typeString, Description: "a size, for example 512KiB or 16MiB"},
		reflect.TypeFor[config.Disabled](): {Type: "boolean", Description: onByDefault},
		reflect.TypeFor[json.RawMessage](): {},
		reflect.TypeFor[time.Time]():       {Type: typeString, Format: "date-time"},
	}
	named, embedded := map[reflect.Type]bool{}, map[reflect.Type]bool{}
	for _, t := range roots {
		collect(t, base, named, embedded)
	}
	// An embedded struct is part of the struct that embeds it.
	for t := range embedded {
		delete(named, t)
	}
	refs := maps.Clone(base)
	for t := range named {
		refs[t] = &jsonschema.Schema{Ref: "#/components/schemas/" + schemaName(t)}
	}
	b := &specBuilder{
		paths: map[string]map[string]any{}, schemas: map[string]*jsonschema.Schema{},
		opts: &jsonschema.ForOptions{IgnoreInvalidTypes: true, TypeSchemas: refs},
	}
	for t := range named {
		own := maps.Clone(refs)
		delete(own, t)
		src := t
		if v, found := shownAs[t]; found {
			src = v
		}
		sch, err := jsonschema.ForType(src, &jsonschema.ForOptions{IgnoreInvalidTypes: true, TypeSchemas: own})
		if err != nil {
			return nil, err
		}
		fixNullRefs(sch)
		b.schemas[schemaName(t)] = sch
	}
	b.schemas["Error"] = &jsonschema.Schema{
		Type: "object", Required: []string{"error"},
		Properties: map[string]*jsonschema.Schema{
			"error":    {Type: typeString},
			"ingestor": {Type: typeString, Description: "The ingestor that gave the error (Main only)."},
		},
	}
	return b, nil
}

// onByDefault describes a config.Disabled.
const onByDefault = "on or off; on when it is not set"

// fixNullRefs corrects three things that the schema library writes:
//   - {"$ref": X, "type": ["null"]} for a pointer to a named type, which no
//     value can match, becomes {"anyOf": [{"$ref": X}, {"type": "null"}]};
//   - a Go map is null in JSON when it is nil, thus its schema allows null;
//   - a request can leave out a switch that is on by default.
func fixNullRefs(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if s.Ref != "" && (s.Type == "null" || slices.Contains(s.Types, "null")) {
		*s = jsonschema.Schema{AnyOf: []*jsonschema.Schema{{Ref: s.Ref}, {Type: "null"}}, Description: s.Description}
	}
	if s.Type == "object" && s.Properties == nil && s.AdditionalProperties != nil {
		s.Type, s.Types = "", []string{"null", "object"}
	}
	for _, p := range s.Properties {
		fixNullRefs(p)
	}
	s.Required = slices.DeleteFunc(s.Required, func(name string) bool {
		p := s.Properties[name]
		return p != nil && p.Description == onByDefault
	})
	for _, x := range s.AnyOf {
		fixNullRefs(x)
	}
	fixNullRefs(s.Items)
	fixNullRefs(s.AdditionalProperties)
}

// structOf is the struct type that t holds (through pointers, slices and
// maps), or nil.
func structOf(t reflect.Type, base map[reflect.Type]*jsonschema.Schema) reflect.Type {
	for {
		if _, found := base[t]; found {
			return nil
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			t = t.Elem()
		case reflect.Struct:
			return t
		default:
			return nil
		}
	}
}

// collect finds the named struct types that t uses, and the ones that are
// embedded.
func collect(t reflect.Type, base map[reflect.Type]*jsonschema.Schema, named, embedded map[reflect.Type]bool) {
	if t = structOf(t, base); t == nil || named[t] {
		return
	}
	if t.Name() != "" && t.PkgPath() != "" {
		named[t] = true
	}
	if v, found := shownAs[t]; found {
		t = v
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Tag.Get("json") == "-" || (!f.IsExported() && !f.Anonymous) {
			continue
		}
		if et := structOf(f.Type, base); f.Anonymous && f.Tag.Get("json") == "" && et != nil {
			embedded[et] = true
		}
		collect(f.Type, base, named, embedded)
	}
}

const (
	mimeJSON   = "application/json"
	keyName    = "name"
	keySchema  = "schema"
	typeString = "string"
)

var (
	pathParam   = regexp.MustCompile(`\{([^}]+)\}`)
	stringParam = map[string]string{"type": typeString}
)

// content is an OpenAPI content map with one media type.
func content(mime string, schema any) map[string]any {
	m := map[string]any{}
	if schema != nil {
		m[keySchema] = schema
	}
	return map[string]any{mime: m}
}

func (b *specBuilder) op(pattern, summary string, query []string) (map[string]any, error) {
	method, path, found := strings.Cut(pattern, " ")
	if !found {
		return nil, fmt.Errorf("pattern %q has no method", pattern)
	}
	var params []any
	for _, m := range pathParam.FindAllStringSubmatch(path, -1) {
		params = append(params, map[string]any{keyName: m[1], "in": "path", "required": true, keySchema: stringParam})
	}
	for _, q := range query {
		params = append(params, map[string]any{keyName: q, "in": "query", keySchema: stringParam})
	}
	op := map[string]any{"summary": summary, "operationId": operationID(method, path)}
	if len(params) > 0 {
		op["parameters"] = params
	}
	if b.paths[path] == nil {
		b.paths[path] = map[string]any{}
	}
	b.paths[path][strings.ToLower(method)] = op
	return op, nil
}

func (b *specBuilder) addEndpoint(pattern string, e endpoint) error {
	op, err := b.op(pattern, e.summary, e.query)
	if err != nil {
		return err
	}
	if e.body != nil {
		ref, err := b.ref(e.body)
		if err != nil {
			return err
		}
		op["requestBody"] = map[string]any{"required": true, "content": content(mimeJSON, ref)}
	}
	ref, err := b.ref(e.answer)
	if err != nil {
		return err
	}
	op["responses"] = map[string]any{
		"200": answer("OK", content(mimeJSON, ref)),
		"4XX": errorAnswer("A wrong request, no access, or not found"),
		"5XX": errorAnswer("An error of the proxy or of a backend"),
	}
	return nil
}

func errorAnswer(desc string) map[string]any {
	return answer(desc, content(mimeJSON, map[string]string{"$ref": "#/components/schemas/Error"}))
}

func answer(desc string, c map[string]any) map[string]any {
	return map[string]any{"description": desc, "content": c}
}

func (b *specBuilder) addRaw(r rawRoute) {
	op, _ := b.op(r.pattern, r.summary, r.query)
	op["responses"] = map[string]any{
		"200": answer("OK", content(r.contentType, nil)),
		"4XX": errorAnswer("A wrong request, no access, or not found"),
	}
}

// ref is the schema of t: a reference for a named struct type.
func (b *specBuilder) ref(t reflect.Type) (any, error) {
	sch, err := jsonschema.ForType(t, b.opts)
	fixNullRefs(sch)
	return sch, err
}

// schemaName is "package.Type", for example "capture.Info".
func schemaName(t reflect.Type) string {
	pkg := t.PkgPath()
	pkg = pkg[strings.LastIndex(pkg, "/")+1:]
	return pkg + "." + t.Name()
}

// operationID is the method and the path in camel case, for example
// getCapturesIdItems.
func operationID(method, path string) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(method))
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return slices.Contains([]rune("/{}-_."), r) }) {
		if part == "api" || part == "v1" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

// openAPI serves the OpenAPI document.
func (s *Server) openAPI(w http.ResponseWriter, _ *http.Request) {
	doc, err := OpenAPI(s.Version)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", mimeJSON)
	_, _ = w.Write(doc)
}
