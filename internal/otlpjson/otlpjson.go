// Package otlpjson encodes and decodes OTLP/JSON. It is protojson with one
// difference required by the OTLP spec: trace and span ids are hex strings,
// not base64.
package otlpjson

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

var idKeys = map[string]bool{
	"traceId": true, "spanId": true, "parentSpanId": true,
	"trace_id": true, "span_id": true, "parent_span_id": true,
	"profileId": true, "profile_id": true,
}

// Unmarshal decodes OTLP/JSON into msg.
func Unmarshal(data []byte, msg proto.Message) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	convert(v, hexToB64)
	fixed, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(fixed, msg); err != nil {
		return err
	}
	model.ResolveRefs(msg)
	return nil
}

// Marshal encodes msg as OTLP/JSON.
func Marshal(msg proto.Message) ([]byte, error) {
	b, err := protojson.Marshal(msg)
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	convert(v, b64ToHex)
	return json.Marshal(v)
}

func convert(v any, fn func(string) string) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok && idKeys[k] {
				x[k] = fn(s)
				continue
			}
			convert(val, fn)
		}
	case []any:
		for _, e := range x {
			convert(e, fn)
		}
	}
}

func hexToB64(s string) string {
	if s == "" {
		return s
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return s // not hex: maybe already base64
	}
	return base64.StdEncoding.EncodeToString(b)
}

func b64ToHex(s string) string {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return s
	}
	return hex.EncodeToString(b)
}
