// Package otlpjson encodes and decodes OTLP/JSON. It is protojson with one
// difference required by the OTLP spec: trace and span ids are hex strings,
// not base64.
package otlpjson

import (
	"bytes"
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
	opts := protojson.UnmarshalOptions{DiscardUnknown: true}
	if err := opts.Unmarshal(rewriteIDs(data, hexToB64, false), msg); err != nil {
		// protojson is stricter than encoding/json: it refuses a repeated
		// key and invalid UTF-8.
		fixed, ferr := lenient(data)
		if ferr != nil {
			return ferr
		}
		if err := opts.Unmarshal(fixed, msg); err != nil {
			return err
		}
	}
	model.ResolveRefs(msg)
	return nil
}

// lenient converts the ids of data through encoding/json.
func lenient(data []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	convert(v, hexToB64)
	return json.Marshal(v)
}

// Marshal encodes msg as OTLP/JSON.
func Marshal(msg proto.Message) ([]byte, error) {
	b, err := protojson.Marshal(msg)
	if err != nil {
		return nil, err
	}
	return rewriteIDs(b, b64ToHex, true), nil // protojson adds spaces at random
}

// rewriteIDs copies the JSON text data and changes the string values of
// the id keys with fn; compact leaves out the white space. It does not
// check the JSON: text that is not JSON stays as it is.
func rewriteIDs(data []byte, fn func(string) string, compact bool) []byte {
	out := make([]byte, 0, len(data)+len(data)/8)
	var key, value bool // key: the last token is an id key; value: its ":" too
	for i := 0; i < len(data); {
		switch c := data[i]; c {
		case '"':
			str := scanString(data[i:])
			text := string(bytes.Trim(str, `"`))
			if value {
				out = append(out, '"')
				out = append(out, fn(text)...)
				out = append(out, '"')
			} else {
				out = append(out, str...)
			}
			key, value = !value && idKeys[text], false
			i += len(str)
		case ' ', '\t', '\r', '\n':
			if !compact {
				out = append(out, c)
			}
			i++
		default:
			key, value = false, key && c == ':'
			out = append(out, c)
			i++
		}
	}
	return out
}

// scanString returns the JSON string at the start of b, with its quotes.
// Without an end, it is all of b.
func scanString(b []byte) []byte {
	for i := 1; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return b[:i+1]
		}
	}
	return b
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
